package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"

	"telegramarchivekit/internal/archive"
)

type stubCloseInvoker struct {
	label  string
	mu     sync.Mutex
	closed bool
}

func (s *stubCloseInvoker) Invoke(context.Context, bin.Encoder, bin.Decoder) error { return nil }
func (s *stubCloseInvoker) Close() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	return nil
}
func (s *stubCloseInvoker) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

type stubDCBackend struct {
	homeDC            int
	homeAPICalls      int
	foreignCalls      map[int]int
	foreignHadTimeout map[int]bool
	foreignInvokers   []*stubCloseInvoker
	homeAPI           *tg.Client
}

func (b *stubDCBackend) HomeDC() int { return b.homeDC }
func (b *stubDCBackend) HomeAPI() *tg.Client {
	b.homeAPICalls++
	if b.homeAPI == nil {
		b.homeAPI = tg.NewClient(&stubCloseInvoker{label: "home-api"})
	}
	return b.homeAPI
}
func (b *stubDCBackend) ForeignDC(ctx context.Context, dcID int, _ int64) (telegram.CloseInvoker, error) {
	if b.foreignCalls == nil {
		b.foreignCalls = map[int]int{}
	}
	if b.foreignHadTimeout == nil {
		b.foreignHadTimeout = map[int]bool{}
	}
	_, hasDeadline := ctx.Deadline()
	b.foreignHadTimeout[dcID] = hasDeadline
	b.foreignCalls[dcID]++
	inv := &stubCloseInvoker{label: "foreign"}
	b.foreignInvokers = append(b.foreignInvokers, inv)
	return inv, nil
}

func TestNativeDCPoolUsesHomeAPIAndRecyclesStalledForeignDC(t *testing.T) {
	backend := &stubDCBackend{homeDC: 5}
	pool := newNativeDCPoolWithBackend(backend, 8)
	defer pool.Close()

	// Home DC (5) and dc=0 must go directly to the multiplexed primary HomeAPI (gen=0),
	// NEVER calling ForeignDC(5) (which causes 400 DC_ID_INVALID) and NEVER opening pool.DC.
	if _, gen, err := pool.API(context.Background(), 5); err != nil || gen != 0 {
		t.Fatalf("home DC 5: gen=%d err=%v", gen, err)
	}
	if _, gen, err := pool.API(context.Background(), 0); err != nil || gen != 0 {
		t.Fatalf("dc=0: gen=%d err=%v", gen, err)
	}
	if backend.homeAPICalls != 2 {
		t.Fatalf("expected HomeAPI used for home DC calls, got %d", backend.homeAPICalls)
	}
	if backend.foreignCalls[5] != 0 {
		t.Fatalf("ForeignDC must NEVER be called for home DC 5, got %d", backend.foreignCalls[5])
	}

	// Foreign DC (2) must open with a bounded deadline context and cache its generation.
	_, gen1, err := pool.API(context.Background(), 2)
	if err != nil || gen1 == 0 {
		t.Fatalf("foreign DC 2 open: gen=%d err=%v", gen1, err)
	}
	if !backend.foreignHadTimeout[2] {
		t.Fatal("ForeignDC must receive a bounded timeout context")
	}
	_, gen1Again, err := pool.API(context.Background(), 2)
	if err != nil || gen1Again != gen1 {
		t.Fatalf("foreign DC 2 cache miss: got gen %d want %d (err=%v)", gen1Again, gen1, err)
	}
	if backend.foreignCalls[2] != 1 {
		t.Fatalf("expected ForeignDC(2) called once, got %d", backend.foreignCalls[2])
	}

	// One timeout followed by a success resets the consecutive timeout counter.
	pool.ReportTimeout(2, gen1)
	pool.ReportSuccess(2, gen1)
	pool.ReportTimeout(2, gen1)
	if _, g, _ := pool.API(context.Background(), 2); g != gen1 {
		t.Fatalf("expected single timeout not to recycle pool, got gen %d want %d", g, gen1)
	}

	// A second consecutive timeout must evict and close the stalled pool, opening gen2.
	pool.ReportTimeout(2, gen1)
	_, gen2, err := pool.API(context.Background(), 2)
	if err != nil || gen2 == gen1 {
		t.Fatalf("expected recycled pool generation != %d, got %d (err=%v)", gen1, gen2, err)
	}
	if backend.foreignCalls[2] != 2 {
		t.Fatalf("expected ForeignDC(2) reopened after recycle, got %d", backend.foreignCalls[2])
	}
	deadline := time.Now().Add(time.Second)
	for !backend.foreignInvokers[0].isClosed() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !backend.foreignInvokers[0].isClosed() {
		t.Fatal("expected recycled foreign DC invoker to be closed")
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("invalid handle") }

func TestResilientLogWriterIgnoresBrokenStderr(t *testing.T) {
	var fileBuf bytes.Buffer
	w := resilientLogWriter{primary: &fileBuf, secondary: failingWriter{}}
	msg := []byte("native-dl: test log line\n")
	n, err := w.Write(msg)
	if err != nil || n != len(msg) {
		t.Fatalf("resilientLogWriter.Write = (%d, %v), want (%d, nil)", n, err, len(msg))
	}
	if fileBuf.String() != string(msg) {
		t.Fatalf("primary log buffer = %q, want %q", fileBuf.String(), string(msg))
	}
}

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
