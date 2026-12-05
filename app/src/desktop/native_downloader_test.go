package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"telegramarchivekit/internal/archive"
)

func TestPartFileChunkBitmapPauseResumeAndCommit(t *testing.T) {
	cacheDir := t.TempDir()
	mediaDir := t.TempDir()

	// 10 chunks: 9 full 512 KB chunks + 1 tail chunk (123,456 bytes) = 4,842,048 bytes.
	totalSize := int64(9*nativeChunkSize + 123456)
	payload := make([]byte, totalSize)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	wantHash := sha256.Sum256(payload)

	const (
		chatID int64 = 1001234567
		msgID  int   = 42
		docID  int64 = 987654321
	)
	finalName := finalMediaFileName(chatID, msgID, "big_video.mp4", ".mp4")
	if gotID := archive.MessageIDFromFilename(finalName); gotID != "42" {
		t.Fatalf("finalMediaFileName %q did not match archive.MessageIDFromFilename: got %q", finalName, gotID)
	}

	// Pass 1: Download 9 of 10 chunks concurrently (out of order) then simulate Pause.
	pf1, err := openPartFile(cacheDir, chatID, msgID, docID, totalSize, finalName)
	if err != nil {
		t.Fatal(err)
	}
	if pf1.ResumedBytes() != 0 {
		t.Fatalf("expected 0 resumed bytes on fresh part file, got %d", pf1.ResumedBytes())
	}
	if len(pf1.MissingChunks()) != 10 {
		t.Fatalf("expected 10 missing chunks, got %d", len(pf1.MissingChunks()))
	}

	var wg sync.WaitGroup
	// Download chunks 0..8 concurrently, leaving chunk 9 un-downloaded.
	for _, idx := range []int{8, 2, 5, 0, 7, 1, 6, 3, 4} {
		wg.Add(1)
		go func(chunkIdx int) {
			defer wg.Done()
			start := int64(chunkIdx) * int64(nativeChunkSize)
			end := start + chunkExpectedLen(chunkIdx, nativeChunkSize, totalSize)
			if err := pf1.WriteChunk(chunkIdx, payload[start:end]); err != nil {
				t.Errorf("WriteChunk(%d) failed: %v", chunkIdx, err)
			}
		}(idx)
	}
	wg.Wait()

	// Simulate user pressing Pause.
	if err := pf1.ClosePreserve(); err != nil {
		t.Fatal(err)
	}

	// Verify peekPartResumedBytes sees all 9 chunks before resuming.
	wantResumed := int64(9 * nativeChunkSize)
	if peeked := peekPartResumedBytes(cacheDir, chatID, msgID); peeked != wantResumed {
		t.Fatalf("peekPartResumedBytes=%d want %d", peeked, wantResumed)
	}

	// Pass 2: Reopen part file (Resume) -> only chunk 9 should be missing!
	pf2, err := openPartFile(cacheDir, chatID, msgID, docID, totalSize, finalName)
	if err != nil {
		t.Fatal(err)
	}
	if pf2.ResumedBytes() != wantResumed {
		t.Fatalf("expected ResumedBytes=%d, got %d", wantResumed, pf2.ResumedBytes())
	}
	missing := pf2.MissingChunks()
	if len(missing) != 1 || missing[0] != 9 {
		t.Fatalf("expected only chunk [9] missing after resume, got %v", missing)
	}

	// Download ONLY the remaining final chunk.
	lastStart := int64(9) * int64(nativeChunkSize)
	if err := pf2.WriteChunk(9, payload[lastStart:]); err != nil {
		t.Fatal(err)
	}
	if !pf2.IsComplete() {
		t.Fatal("expected partFile.IsComplete() == true after writing final chunk")
	}

	// Commit sequentially into mediaDir and verify exact byte integrity + cache cleanup.
	finalPath, err := pf2.CommitToMediaDir(context.Background(), mediaDir, finalName)
	if err != nil {
		t.Fatal(err)
	}
	gotBytes, err := os.ReadFile(finalPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotBytes, payload) {
		gotHash := sha256.Sum256(gotBytes)
		t.Fatalf("committed file hash mismatch: got %x want %x (len %d vs %d)", gotHash, wantHash, len(gotBytes), len(payload))
	}
	dataPath, metaPath := partPaths(cacheDir, msgID)
	if _, err := os.Stat(dataPath); !os.IsNotExist(err) {
		t.Fatalf("expected .part to be removed after commit, stat err=%v", err)
	}
	if _, err := os.Stat(metaPath); !os.IsNotExist(err) {
		t.Fatalf("expected .part.meta to be removed after commit, stat err=%v", err)
	}
}

func TestPartFileInvalidatesStaleDocIDOrSize(t *testing.T) {
	cacheDir := t.TempDir()
	totalSize := int64(2 * nativeChunkSize)
	chunk := bytes.Repeat([]byte{0xAB}, nativeChunkSize)

	pf1, err := openPartFile(cacheDir, 1001, 7, 555, totalSize, "1001_7_a.bin")
	if err != nil {
		t.Fatal(err)
	}
	if err := pf1.WriteChunk(0, chunk); err != nil {
		t.Fatal(err)
	}
	if err := pf1.ClosePreserve(); err != nil {
		t.Fatal(err)
	}

	// Reopening with a different DocID must discard stale partial state cleanly.
	pf2, err := openPartFile(cacheDir, 1001, 7, 999, totalSize, "1001_7_a.bin")
	if err != nil {
		t.Fatal(err)
	}
	defer pf2.ClosePreserve()
	if pf2.ResumedBytes() != 0 {
		t.Fatalf("expected stale DocID to reset resumed bytes to 0, got %d", pf2.ResumedBytes())
	}
	if len(pf2.MissingChunks()) != 2 {
		t.Fatalf("expected all 2 chunks missing after DocID mismatch, got %v", pf2.MissingChunks())
	}
}

func TestSanitizeAndFinalMediaFileName(t *testing.T) {
	got := finalMediaFileName(123456, 89, `bad:name/with*chars?.mp4`, ".mp4")
	if filepath.Base(got) != got {
		t.Fatalf("expected clean basename, got %q", got)
	}
	if archive.MessageIDFromFilename(got) != "89" {
		t.Fatalf("MessageIDFromFilename failed for %q", got)
	}
	noExt := finalMediaFileName(123456, 90, "", ".jpg")
	if archive.MessageIDFromFilename(noExt) != "90" {
		t.Fatalf("MessageIDFromFilename failed for %q", noExt)
	}
}
