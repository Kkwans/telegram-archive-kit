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
	"github.com/gotd/td/tgerr"

	takapp "telegramarchivekit/internal/app"
	"telegramarchivekit/internal/archive"
)

func TestShortTransfersKeepSubTickSpeedAndAllCompletions(t *testing.T) {
	var snapshot takapp.NativeDownloadProgress
	tracker := newNativeProgressTracker(t.TempDir(), 42, nil, func(p takapp.NativeDownloadProgress) { snapshot = p })
	tracker.StartFile(1, "small.jpg", "image", 65536, 32768)
	start := time.Now().Add(-50 * time.Millisecond)
	tracker.active[1].startedAt = start
	tracker.active[1].samples[0].at = start
	tracker.AddBytes(1, 32768)
	tracker.Emit("正在下载", "")
	if len(snapshot.Active) != 1 || snapshot.Active[0].Speed <= 0 {
		t.Fatalf("no rate after the only data block: %+v", snapshot.Active)
	}
	tracker.FinishFile(1, 65536)
	for i := 2; i <= 80; i++ {
		tracker.StartFile(i, "small.jpg", "image", 4096, 0)
		tracker.AddBytes(i, 4096)
		tracker.FinishFile(i, 4096)
	}
	tracker.Emit("已完成", "")
	if len(snapshot.Completed) != 80 || len(snapshot.Active) != 0 || snapshot.DoneDelta != 80 {
		t.Fatalf("burst lost: %d completed, %d active", len(snapshot.Completed), len(snapshot.Active))
	}
	first := snapshot.Completed[79]
	if first.ID != "1" || first.Percent != 100 || first.ElapsedMs <= 0 || first.Speed <= 0 || first.Speed > 32768/0.05 {
		t.Fatalf("invalid resumed file metrics: %+v", first)
	}
}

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

func TestNativeConnPoolDistributesHomeSlotsAndRecyclesStalledForeignDC(t *testing.T) {
	var (
		mu                sync.Mutex
		foreignCalls      = map[int]int{}
		foreignHadTimeout = map[int]bool{}
		foreignInvokers   []*stubCloseInvoker
	)
	pool := newNativeConnPoolWithOpener(5, 3, func(ctx context.Context, dcID int, _ int) (telegram.CloseInvoker, error) {
		mu.Lock()
		defer mu.Unlock()
		_, hasDeadline := ctx.Deadline()
		foreignHadTimeout[dcID] = hasDeadline
		foreignCalls[dcID]++
		inv := &stubCloseInvoker{label: "foreign"}
		foreignInvokers = append(foreignInvokers, inv)
		return inv, nil
	})
	defer pool.Close()

	// Register 3 independent home DC TCP slots.
	for i := 0; i < 3; i++ {
		pool.AddHomeAPI(tg.NewClient(&stubCloseInvoker{label: "home"}))
	}

	// Acquiring 3 concurrent leases on home DC (5) must spread across all 3 slots
	// (1 per slot before any slot takes a 2nd in-flight RPC), NEVER opening ForeignDC(5).
	l1, err := pool.Acquire(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	l2, err := pool.Acquire(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	l3, err := pool.Acquire(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	seenSlots := map[int]bool{l1.slotID: true, l2.slotID: true, l3.slotID: true}
	if len(seenSlots) != 3 {
		t.Fatalf("expected 3 leases distributed across 3 distinct home slots, got %v", seenSlots)
	}
	if foreignCalls[5] != 0 {
		t.Fatalf("ForeignDC must NEVER be called for home DC 5, got %d", foreignCalls[5])
	}
	// Reporting a timeout on slot l1 cools it down so the next acquire avoids it.
	cooledSlot := l1.slotID
	l1.ReportTimeout()
	l1.Release()
	l2.Release()
	l3.Release()
	nextLease, err := pool.Acquire(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	if nextLease.slotID == cooledSlot {
		t.Fatalf("expected cooled-down slot %d to be skipped for healthy sibling slot", cooledSlot)
	}
	nextLease.Release()

	// Foreign DC (2) opens with bounded deadline context; concurrent acquires grow slots.
	f1, err := pool.Acquire(context.Background(), 2)
	if err != nil || f1.gen == 0 {
		t.Fatalf("foreign DC 2 open: gen=%d err=%v", f1.gen, err)
	}
	if !foreignHadTimeout[2] {
		t.Fatal("ForeignDC opener must receive a bounded timeout context")
	}
	f2, err := pool.Acquire(context.Background(), 2)
	if err != nil || f2.gen == f1.gen {
		t.Fatalf("expected second concurrent foreign acquire to open distinct slot, got gen=%d vs %d (err=%v)", f2.gen, f1.gen, err)
	}
	f2.Release()

	// Single timeout + success resets counter; 2 consecutive timeouts evict & close slot f1.
	f1.ReportTimeout()
	f1.ReportSuccess()
	f1.ReportTimeout()
	f1.ReportTimeout()
	f1.Release()

	deadline := time.Now().Add(time.Second)
	for !foreignInvokers[0].isClosed() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !foreignInvokers[0].isClosed() {
		t.Fatal("expected stalled foreign DC slot invoker to be closed after 2 consecutive timeouts")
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

func TestPartFileResumeRechecksTruncatedChunks(t *testing.T) {
	cache, media := t.TempDir(), t.TempDir()
	payload := bytes.Repeat([]byte{0xab}, 2*nativeChunkSize+37)
	open := func() *partFile {
		p, err := openPartFile(cache, 123, 7, 999, int64(len(payload)), "test.bin")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = p.ClosePreserve() })
		return p
	}
	p := open()
	for i := 0; i < 2; i++ {
		if err := p.WriteChunk(i, payload[i*nativeChunkSize:(i+1)*nativeChunkSize]); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.ClosePreserve(); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(p.dataPath, nativeChunkSize+1); err != nil {
		t.Fatal(err)
	}
	if got := peekPartResumedBytes(cache, 123, 7); got != nativeChunkSize {
		t.Errorf("preview counted %d bytes, want one intact chunk", got)
	}
	resumed := open()
	if got := resumed.ResumedBytes(); got != nativeChunkSize {
		t.Errorf("resumed %d bytes, want one intact chunk", got)
	}
	for _, i := range resumed.MissingChunks() {
		if err := resumed.WriteChunk(i, payload[i*nativeChunkSize:min((i+1)*nativeChunkSize, len(payload))]); err != nil {
			t.Fatal(err)
		}
	}
	path, err := resumed.CommitToMediaDir(t.Context(), media, "test.bin")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("committed corrupt media after resume (size %d, err %v)", len(got), err)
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

func TestNativeConnPoolAutoEvictsStalledHomeSlotAndRespawns(t *testing.T) {
	pool := newNativeConnPoolWithOpener(5, 2, nil)
	defer pool.Close()

	var (
		mu       sync.Mutex
		canceled bool
		respawns int
		doneCh   = make(chan struct{}, 2)
	)
	pool.SetHomeSpawner(func() {
		mu.Lock()
		respawns++
		mu.Unlock()
		pool.AddHomeAPIWithCancel(tg.NewClient(&stubCloseInvoker{label: "respawned"}), func() {})
		doneCh <- struct{}{}
	})
	pool.AddHomeAPIWithCancel(tg.NewClient(&stubCloseInvoker{label: "worker-1"}), func() {
		mu.Lock()
		canceled = true
		mu.Unlock()
	})

	lease, err := pool.Acquire(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	origID := lease.slotID
	// 1st timeout cools down only; 2nd consecutive timeout evicts, cancels, and respawns.
	lease.ReportTimeout()
	mu.Lock()
	c1 := canceled
	mu.Unlock()
	if c1 {
		t.Fatal("single timeout must not evict home slot")
	}
	lease.ReportTimeout()
	lease.Release()

	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected stalled home slot eviction to trigger respawn")
	}
	mu.Lock()
	c2, rc := canceled, respawns
	mu.Unlock()
	if !c2 || rc != 1 {
		t.Fatalf("expected canceled=true respawns=1, got canceled=%v respawns=%d", c2, rc)
	}
	next, err := pool.Acquire(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Release()
	if next.slotID == origID {
		t.Fatalf("expected new respawned slot ID, still got evicted slot %d", origID)
	}
}

func TestNativeConnPoolRecycleAllRotatesEpochAndRespawns(t *testing.T) {
	var (
		mu              sync.Mutex
		foreignInvokers []*stubCloseInvoker
		workerCancels   int
		respawnCh       = make(chan struct{}, 4)
	)
	pool := newNativeConnPoolWithOpener(5, 2, func(ctx context.Context, dcID int, _ int) (telegram.CloseInvoker, error) {
		inv := &stubCloseInvoker{label: "foreign"}
		mu.Lock()
		foreignInvokers = append(foreignInvokers, inv)
		mu.Unlock()
		return inv, nil
	})
	defer pool.Close()

	// 1 non-recyclable primary + 2 recyclable workers
	pool.AddHomeAPI(tg.NewClient(&stubCloseInvoker{label: "primary"}))
	for i := 0; i < 2; i++ {
		pool.AddHomeAPIWithCancel(tg.NewClient(&stubCloseInvoker{label: "worker"}), func() {
			mu.Lock()
			workerCancels++
			mu.Unlock()
		})
	}
	pool.SetHomeSpawner(func() {
		pool.AddHomeAPIWithCancel(tg.NewClient(&stubCloseInvoker{label: "fresh"}), func() {})
		respawnCh <- struct{}{}
	})

	fLease, err := pool.Acquire(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	fLease.Release()

	oldEpoch := pool.EpochContext()
	if oldEpoch.Err() != nil {
		t.Fatal("epoch context should be active before RecycleAll")
	}

	pool.RecycleAll("proxy-switch")

	if oldEpoch.Err() == nil {
		t.Fatal("RecycleAll must cancel previous epoch context immediately")
	}
	if pool.EpochContext().Err() != nil {
		t.Fatal("new epoch context must be active after RecycleAll")
	}
	for i := 0; i < 2; i++ {
		select {
		case <-respawnCh:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for respawn #%d", i+1)
		}
	}
	mu.Lock()
	wc := workerCancels
	invs := append([]*stubCloseInvoker(nil), foreignInvokers...)
	mu.Unlock()
	if wc != 2 {
		t.Fatalf("expected 2 worker cancels, got %d", wc)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(invs) > 0 && invs[0].isClosed() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(invs) == 0 || !invs[0].isClosed() {
		t.Fatal("RecycleAll must close all existing foreign DC slots")
	}
}

func TestRecycleAllRestoresFullTargetWorkersEvenIfPreviouslyLost(t *testing.T) {
	pool := newNativeConnPoolWithOpener(5, 2, nil)
	defer pool.Close()

	// Only primary slot exists (simulating workers previously dropped during a proxy restart).
	pool.AddHomeAPI(tg.NewClient(&stubCloseInvoker{label: "primary"}))
	pool.SetTargetWorkers(3)

	respawnCh := make(chan struct{}, 6)
	pool.SetHomeSpawner(func() {
		pool.AddHomeAPIWithCancel(tg.NewClient(&stubCloseInvoker{label: "fresh-worker"}), func() {})
		respawnCh <- struct{}{}
	})

	pool.RecycleAll("proxy-switch")

	for i := 0; i < 3; i++ {
		select {
		case <-respawnCh:
		case <-time.After(2 * time.Second):
			t.Fatalf("expected RecycleAll to respawn full targetWorkers=3, stopped at %d", i)
		}
	}
	if got := pool.HomeSlotCount(); got != 4 {
		t.Fatalf("expected primary + 3 fresh workers = 4 slots, got %d", got)
	}
}

type nativeMediaFixture struct {
	peerID int64
	docID  int64
}

func (s nativeMediaFixture) Invoke(_ context.Context, in bin.Encoder, out bin.Decoder) error {
	switch req := in.(type) {
	case *tg.MessagesGetMessagesRequest:
		out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{Messages: []tg.MessageClass{
			&tg.Message{ID: 4, PeerID: &tg.PeerChat{ChatID: s.peerID},
				Media: &tg.MessageMediaDocument{Document: &tg.Document{ID: s.docID, Size: nativeChunkSize + 1, DCID: 1}}},
		}}
	case *tg.UploadGetFileRequest:
		if req.Location.(*tg.InputDocumentFileLocation).ID == 1 {
			return tgerr.New(400, "FILE_REFERENCE_EXPIRED")
		}
		out.(*tg.UploadFileBox).File = &tg.UploadFile{Bytes: []byte{0xbb}}
	default:
		return errors.New("unexpected fixture request")
	}
	return nil
}

func TestNativeMediaLocationRejectsUnrelatedDialog(t *testing.T) {
	api := tg.NewClient(nativeMediaFixture{peerID: 8, docID: 2})
	locations, err := fetchMediaLocations(t.Context(), api, &tg.InputPeerChat{ChatID: 7}, []int{4}, map[int]takapp.NativeDownloadItem{4: {MsgID: 4}})
	if err == nil || locations[4] != nil {
		t.Fatalf("resolved message 4 in another dialog: %+v, err=%v", locations[4], err)
	}
}

func TestNativeRefreshDoesNotSpliceDifferentDocuments(t *testing.T) {
	cache, media := t.TempDir(), t.TempDir()
	api := tg.NewClient(nativeMediaFixture{peerID: 7, docID: 2})
	pool := newNativeConnPoolWithOpener(1, 2, nil)
	defer pool.Close()
	pool.AddHomeAPI(api)
	item := takapp.NativeDownloadItem{MsgID: 4, FileName: "fixture.bin"}
	mf := resolvedFromDocument(4, &tg.Document{ID: 1, Size: nativeChunkSize + 1, DCID: 1}, item.FileName, "file")
	p, err := openPartFile(cache, 7, 4, 1, mf.Size, item.FileName)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.WriteChunk(0, bytes.Repeat([]byte{0xaa}, nativeChunkSize)); err != nil {
		t.Fatal(err)
	}
	if err := p.ClosePreserve(); err != nil {
		t.Fatal(err)
	}
	err = downloadSingleMediaFile(t.Context(), api, pool, &tg.InputPeerChat{ChatID: 7},
		takapp.NativeDownloadRequest{ChatID: 7, MediaDir: media, Threads: 1}, cache, mf, item,
		newNativeProgressTracker(cache, 7, []takapp.NativeDownloadItem{item}, nil))
	if err == nil {
		t.Error("download reported success using chunks from two distinct document IDs")
	}
	if files, err := os.ReadDir(media); err != nil || len(files) != 0 {
		t.Fatalf("mixed documents committed: %v, err=%v", files, err)
	}
	if got := peekPartResumedBytes(cache, 7, 4); got != nativeChunkSize {
		t.Errorf("original document progress lost: got %d", got)
	}
}

func TestNativeDownloadPeerCacheSeparatesNumericIDCollisions(t *testing.T) {
	s := NewOnlineService(t.TempDir())
	s.saveCache("fixture", OnlineChatsDTO{Chats: []OnlineChat{
		{Peer: "user:7", ID: 7, Type: "private", AccessHash: 1},
		{Peer: "channel:7", ID: 7, Type: "channel", AccessHash: 2},
	}})
	d := newNativeDownloader(s)
	user, err := d.resolveDownloadPeer(t.Context(), nil, "fixture", 7, "personal_chat")
	if _, ok := user.(*tg.InputPeerUser); !ok || err != nil {
		t.Fatalf("user lookup = %T %v", user, err)
	}
	channel, err := d.resolveDownloadPeer(t.Context(), nil, "fixture", 7, "private_channel")
	if p, ok := channel.(*tg.InputPeerChannel); !ok || p.AccessHash != 2 || err != nil {
		t.Fatalf("channel lookup after user with same ID = %T %v", channel, err)
	}
}

func TestNativeDownloaderCurrentProxyUsesLiveResolver(t *testing.T) {
	dl := newNativeDownloader(nil)
	if got := dl.currentProxy("http://127.0.0.1:1111"); got != "http://127.0.0.1:1111" {
		t.Fatalf("fallback proxy mismatch: %q", got)
	}
	port := "http://127.0.0.1:2222"
	dl.SetProxyResolver(func() string { return port })
	if got := dl.currentProxy("http://127.0.0.1:1111"); got != "http://127.0.0.1:2222" {
		t.Fatalf("live resolver port 1 mismatch: %q", got)
	}
	port = "http://127.0.0.1:3333"
	if got := dl.currentProxy("http://127.0.0.1:1111"); got != "http://127.0.0.1:3333" {
		t.Fatalf("live resolver port 2 mismatch: %q", got)
	}
}
