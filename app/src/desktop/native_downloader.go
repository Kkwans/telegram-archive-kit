package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"mime"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/dcs"
	"github.com/gotd/td/telegram/query/dialogs"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	takapp "telegramarchivekit/internal/app"
)

type nativeDownloader struct {
	online            *OnlineService
	cacheRootOverride string
}

func newNativeDownloader(online *OnlineService) *nativeDownloader {
	return &nativeDownloader{online: online}
}

type resolvedMediaFile struct {
	MsgID    int
	DocID    int64
	DCID     int
	Size     int64
	IsPhoto  bool
	FileName string
	Kind     string
	Location tg.InputFileLocationClass
}

type nativeDCEntry struct {
	invoker  tg.Invoker
	closer   func() error
	gen      uint64
	timeouts atomic.Int32
}

type nativeDCBackend interface {
	HomeDC() int
	HomeAPI() *tg.Client
	ForeignDC(ctx context.Context, dcID int, maxConn int64) (telegram.CloseInvoker, error)
}

type telegramDCBackend struct {
	client *telegram.Client
	homeDC int
}

func (b telegramDCBackend) HomeDC() int         { return b.homeDC }
func (b telegramDCBackend) HomeAPI() *tg.Client { return b.client.API() }
func (b telegramDCBackend) ForeignDC(ctx context.Context, dcID int, maxConn int64) (telegram.CloseInvoker, error) {
	return b.client.DC(ctx, dcID, maxConn)
}

type nativeDCPool struct {
	backend     nativeDCBackend
	homeDC      int
	maxConn     int64
	initTimeout time.Duration
	mu          sync.Mutex
	initMu      sync.Mutex // serializes per-DC creation to prevent concurrent auth.export storms
	nextGen     uint64
	pool        map[int]*nativeDCEntry
}

func newNativeDCPool(client *telegram.Client, maxConn int) *nativeDCPool {
	homeDC := client.Config().ThisDC
	return newNativeDCPoolWithBackend(telegramDCBackend{client: client, homeDC: homeDC}, maxConn)
}

func newNativeDCPoolWithBackend(backend nativeDCBackend, maxConn int) *nativeDCPool {
	if maxConn < 2 {
		maxConn = 2
	}
	// Keep foreign DC pool size conservative (<=4) to avoid triggering Telegram's
	// multi-connection FLOOD_WAIT(0) / gotd pool.DC handshake congestion.
	if maxConn > 4 {
		maxConn = 4
	}
	return &nativeDCPool{
		backend:     backend,
		homeDC:      backend.HomeDC(),
		maxConn:     int64(maxConn),
		initTimeout: 25 * time.Second,
		pool:        make(map[int]*nativeDCEntry),
	}
}

// API returns a *tg.Client for dcID along with a pool generation token (0 for
// the primary multiplexed HomeAPI connection, >0 for a foreign DC pool).
func (p *nativeDCPool) API(ctx context.Context, dcID int) (*tg.Client, uint64, error) {
	targetDC := dcID
	if targetDC <= 0 || (p.homeDC > 0 && targetDC == p.homeDC) {
		// Home DC uses the primary multiplexed telegram.Client connection
		// (client.API()) directly:
		// 1. MTProto natively multiplexes concurrent upload.getFile RPCs over
		//    one connection without pool.DC's exclusive checkout lock.
		// 2. Avoids gotd/td pool.DC's connection-slot leak on ctx timeout and
		//    stalled-connection recycling bug (pool/pool.go:185,258).
		// 3. Keeps invokeConn's automatic reconnect & retry intact.
		return p.backend.HomeAPI(), 0, nil
	}

	p.mu.Lock()
	if entry, ok := p.pool[targetDC]; ok && entry.invoker != nil {
		inv, gen := entry.invoker, entry.gen
		p.mu.Unlock()
		return tg.NewClient(inv), gen, nil
	}
	p.mu.Unlock()

	p.initMu.Lock()
	defer p.initMu.Unlock()

	p.mu.Lock()
	if entry, ok := p.pool[targetDC]; ok && entry.invoker != nil {
		inv, gen := entry.invoker, entry.gen
		p.mu.Unlock()
		return tg.NewClient(inv), gen, nil
	}
	p.mu.Unlock()

	initTimeout := p.initTimeout
	if initTimeout <= 0 {
		initTimeout = 25 * time.Second
	}
	initCtx, cancel := context.WithTimeout(ctx, initTimeout)
	inv, err := p.backend.ForeignDC(initCtx, targetDC, p.maxConn)
	cancel()
	if err != nil {
		log.Printf("native-dl: open foreign DC %d pool (homeDC=%d) failed: %v", targetDC, p.homeDC, err)
		return nil, 0, err
	}

	p.mu.Lock()
	p.nextGen++
	gen := p.nextGen
	p.pool[targetDC] = &nativeDCEntry{invoker: inv, closer: inv.Close, gen: gen}
	p.mu.Unlock()
	log.Printf("native-dl: opened foreign DC %d pool (gen=%d maxConn=%d)", targetDC, gen, p.maxConn)
	return tg.NewClient(inv), gen, nil
}

func (p *nativeDCPool) ReportSuccess(dcID int, gen uint64) {
	if gen == 0 {
		return
	}
	p.mu.Lock()
	if entry, ok := p.pool[dcID]; ok && entry.gen == gen {
		entry.timeouts.Store(0)
	}
	p.mu.Unlock()
}

// ReportTimeout tracks consecutive RPC timeouts on a foreign DC pool and
// recycles the pool after 2 consecutive timeouts so a stalled or slot-leaked
// gotd pool.DC cannot poison subsequent downloads.
func (p *nativeDCPool) ReportTimeout(dcID int, gen uint64) {
	if gen == 0 {
		return
	}
	var toClose func() error
	p.mu.Lock()
	if entry, ok := p.pool[dcID]; ok && entry.gen == gen {
		if entry.timeouts.Add(1) >= 2 {
			delete(p.pool, dcID)
			toClose = entry.closer
			log.Printf("native-dl: recycling stalled foreign DC %d pool (gen=%d)", dcID, gen)
		}
	}
	p.mu.Unlock()
	if toClose != nil {
		go func() { _ = toClose() }()
	}
}

func (p *nativeDCPool) Close() {
	p.mu.Lock()
	entries := make([]*nativeDCEntry, 0, len(p.pool))
	for k, e := range p.pool {
		entries = append(entries, e)
		delete(p.pool, k)
	}
	p.mu.Unlock()
	for _, e := range entries {
		if e != nil && e.closer != nil {
			_ = e.closer()
		}
	}
}

type speedSample struct {
	at    time.Time
	bytes int64
}

type activeFileState struct {
	msgID      int
	name       string
	kind       string
	expected   int64
	resumed    int64
	doneBytes  int64
	startedAt  time.Time
	samples    []speedSample
	stageNote  string
}

type nativeProgressTracker struct {
	mu             sync.Mutex
	report         func(takapp.NativeDownloadProgress)
	doneFiles      int
	completedBytes int64
	preResumed     map[int]int64 // msgID -> pre-existing resumed bytes from .part before this run
	active         map[int]*activeFileState
	completed      []takapp.TaskProgress
	netBytes       atomic.Int64 // ONLY newly transferred bytes during this run (for accurate speed!)
	globalSamples  []speedSample
	detail         string
}

func newNativeProgressTracker(cacheDir string, chatID int64, items []takapp.NativeDownloadItem, report func(takapp.NativeDownloadProgress)) *nativeProgressTracker {
	pre := make(map[int]int64, len(items))
	for _, it := range items {
		if rb := peekPartResumedBytes(cacheDir, chatID, it.MsgID); rb > 0 {
			pre[it.MsgID] = rb
		}
	}
	return &nativeProgressTracker{
		report:     report,
		preResumed: pre,
		active:     make(map[int]*activeFileState),
	}
}

func (t *nativeProgressTracker) TotalPreResumed() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	var sum int64
	for _, v := range t.preResumed {
		sum += v
	}
	return sum
}

func (t *nativeProgressTracker) StartFile(msgID int, name, kind string, expected, resumed int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.preResumed, msgID)
	t.active[msgID] = &activeFileState{
		msgID:     msgID,
		name:      name,
		kind:      kind,
		expected:  expected,
		resumed:   resumed,
		doneBytes: resumed,
		startedAt: time.Now(),
		samples:   []speedSample{{at: time.Now(), bytes: 0}},
	}
}

func (t *nativeProgressTracker) AddBytes(msgID int, delta int64) {
	if delta <= 0 {
		return
	}
	t.netBytes.Add(delta)
	t.mu.Lock()
	t.detail = ""
	if st, ok := t.active[msgID]; ok {
		st.doneBytes += delta
		now := time.Now()
		netFile := st.doneBytes - st.resumed
		st.samples = append(st.samples, speedSample{at: now, bytes: netFile})
		if len(st.samples) > 40 {
			st.samples = st.samples[len(st.samples)-40:]
		}
	}
	t.mu.Unlock()
}

func (t *nativeProgressTracker) SetFileStage(msgID int, stage string) {
	t.mu.Lock()
	if st, ok := t.active[msgID]; ok {
		st.stageNote = stage
	}
	t.mu.Unlock()
}

func (t *nativeProgressTracker) FinishFile(msgID int, finalBytes int64) {
	t.mu.Lock()
	st, ok := t.active[msgID]
	delete(t.active, msgID)
	delete(t.preResumed, msgID)
	t.doneFiles++
	if finalBytes <= 0 && st != nil {
		finalBytes = st.doneBytes
	}
	t.completedBytes += finalBytes
	if ok {
		elapsed := time.Since(st.startedAt)
		var speed float64
		if elapsed > 0 && st.doneBytes > st.resumed {
			speed = float64(st.doneBytes-st.resumed) / elapsed.Seconds()
		}
		t.completed = append([]takapp.TaskProgress{{
			ID:          strconv.Itoa(msgID),
			Name:        st.name,
			Kind:        st.kind,
			Percent:     100,
			Transferred: finalBytes,
			Expected:    max(finalBytes, st.expected),
			Speed:       speed,
			ElapsedMs:   elapsed.Milliseconds(),
			Done:        true,
		}}, t.completed...)
		if len(t.completed) > 50 {
			t.completed = t.completed[:50]
		}
	}
	t.mu.Unlock()
}

func (t *nativeProgressTracker) AbortFile(msgID int, preservedBytes int64) {
	t.mu.Lock()
	delete(t.active, msgID)
	if preservedBytes > 0 {
		t.preResumed[msgID] = preservedBytes
	}
	t.mu.Unlock()
}

func (t *nativeProgressTracker) SetDetail(detail string) {
	t.mu.Lock()
	t.detail = detail
	t.mu.Unlock()
}

func (t *nativeProgressTracker) Emit(state, overrideDetail string) {
	if t.report == nil {
		return
	}
	now := time.Now()
	netNow := t.netBytes.Load()

	t.mu.Lock()
	t.globalSamples = append(t.globalSamples, speedSample{at: now, bytes: netNow})
	cutoff := now.Add(-2500 * time.Millisecond)
	keep := 0
	for keep < len(t.globalSamples)-1 && t.globalSamples[keep].at.Before(cutoff) {
		keep++
	}
	if keep > 0 {
		t.globalSamples = t.globalSamples[keep:]
	}
	var speedNow float64
	if len(t.globalSamples) >= 2 {
		first := t.globalSamples[0]
		last := t.globalSamples[len(t.globalSamples)-1]
		if dt := last.at.Sub(first.at).Seconds(); dt >= 0.2 {
			speedNow = float64(last.bytes-first.bytes) / dt
			if speedNow < 0 {
				speedNow = 0
			}
		}
	}

	bytesDelta := t.completedBytes
	for _, v := range t.preResumed {
		bytesDelta += v
	}

	activeIDs := make([]int, 0, len(t.active))
	for id := range t.active {
		activeIDs = append(activeIDs, id)
	}
	sort.Ints(activeIDs)

	activeList := make([]takapp.TaskProgress, 0, len(activeIDs))
	for _, id := range activeIDs {
		st := t.active[id]
		bytesDelta += st.doneBytes
		pct := -1.0
		if st.expected > 0 {
			pct = float64(st.doneBytes) * 100 / float64(st.expected)
			if pct > 100 {
				pct = 100
			}
		}
		var fileSpeed float64
		if len(st.samples) >= 2 {
			fCutoff := now.Add(-2500 * time.Millisecond)
			startIdx := 0
			for startIdx < len(st.samples)-1 && st.samples[startIdx].at.Before(fCutoff) {
				startIdx++
			}
			first := st.samples[startIdx]
			last := st.samples[len(st.samples)-1]
			if dt := last.at.Sub(first.at).Seconds(); dt >= 0.2 {
				fileSpeed = float64(last.bytes-first.bytes) / dt
				if fileSpeed < 0 {
					fileSpeed = 0
				}
			}
		}
		var etaMs int64
		if fileSpeed > 0 && st.expected > st.doneBytes {
			etaMs = int64(float64(st.expected-st.doneBytes) / fileSpeed * 1000)
		}
		name := st.name
		if st.stageNote != "" {
			name = name + " · " + st.stageNote
		}
		activeList = append(activeList, takapp.TaskProgress{
			ID:          strconv.Itoa(id),
			Name:        name,
			Kind:        st.kind,
			Percent:     pct,
			Transferred: st.doneBytes,
			Expected:    st.expected,
			Speed:       fileSpeed,
			ETAMs:       etaMs,
			ElapsedMs:   time.Since(st.startedAt).Milliseconds(),
		})
	}

	completedCopy := make([]takapp.TaskProgress, len(t.completed))
	copy(completedCopy, t.completed)
	doneFiles := t.doneFiles
	detail := t.detail
	if detail == "" {
		detail = overrideDetail
	}
	t.mu.Unlock()

	t.report(takapp.NativeDownloadProgress{
		State:      state,
		Detail:     detail,
		DoneDelta:  doneFiles,
		BytesDelta: bytesDelta,
		SpeedNow:   speedNow,
		Active:     activeList,
		Completed:  completedCopy,
	})
}

func (d *nativeDownloader) Download(ctx context.Context, req takapp.NativeDownloadRequest) error {
	if len(req.Items) == 0 {
		return nil
	}
	blob, appType, err := readTdlSession(req.Namespace)
	if err != nil {
		return fmt.Errorf("未找到 Telegram 会话，请先在账号管理中登录: %w", err)
	}
	storage := &session.StorageMemory{}
	if err := storage.StoreSession(ctx, blob); err != nil {
		return err
	}
	cacheDir, err := nativePartCacheDir(d.cacheRootOverride, req.LibraryRoot, req.Slug)
	if err != nil {
		return fmt.Errorf("初始化断点续传缓存目录失败: %w", err)
	}

	tracker := newNativeProgressTracker(cacheDir, req.ChatID, req.Items, req.Report)
	if pre := tracker.TotalPreResumed(); pre > 0 {
		tracker.Emit("正在连接", fmt.Sprintf("内置断点续传引擎已就绪 · 已恢复 %.1f MB 未完成进度", float64(pre)/(1024*1024)))
	} else {
		tracker.Emit("正在连接", "内置断点续传引擎正在连接 Telegram…")
	}

	appID, appHash := appCredentials(appType)
	client := telegram.NewClient(appID, appHash, telegram.Options{
		SessionStorage: storage,
		Resolver:       dcs.Plain(dcs.PlainOptions{Dial: proxyDialer(req.Proxy)}),
		NoUpdates:      true,
		DialTimeout:    12 * time.Second,
	})

	runErr := client.Run(ctx, func(runCtx context.Context) error {
		peer, perr := d.resolveDownloadPeer(runCtx, client.API(), req.Namespace, req.ChatID, req.ChatType)
		if perr != nil {
			return perr
		}

		tracker.Emit("准备下载", fmt.Sprintf("正在获取 %d 个媒体的最新文件位置…", len(req.Items)))
		itemByID := make(map[int]takapp.NativeDownloadItem, len(req.Items))
		msgIDs := make([]int, 0, len(req.Items))
		for _, it := range req.Items {
			itemByID[it.MsgID] = it
			msgIDs = append(msgIDs, it.MsgID)
		}

		mediaMap, merr := fetchMediaLocations(runCtx, client.API(), peer, msgIDs, itemByID)
		if merr != nil {
			return merr
		}

		// Build work queue in message ID order.
		queue := make([]*resolvedMediaFile, 0, len(msgIDs))
		for _, id := range msgIDs {
			if mf, ok := mediaMap[id]; ok && mf != nil && mf.Location != nil {
				queue = append(queue, mf)
			}
		}
		if len(queue) == 0 {
			return nil
		}

		pool := newNativeDCPool(client, min(4, max(2, req.Concurrent)))
		defer pool.Close()

		// Bound total simultaneous upload.getFile RPCs in flight across all files
		// so high Concurrent*Threads settings cannot overwhelm local proxy buffers
		// or trigger Telegram FLOOD_WAIT connection stalls.
		maxInFlight := min(12, max(4, req.Concurrent*req.Threads))
		inFlightSem := make(chan struct{}, maxInFlight)

		sampleDC := 0
		if len(queue) > 0 {
			sampleDC = queue[0].DCID
		}
		log.Printf("native-dl: start slug=%s chat=%d queue=%d homeDC=%d sampleDC=%d concurrent=%d threads=%d maxInFlight=%d hasProxy=%v",
			req.Slug, req.ChatID, len(queue), pool.homeDC, sampleDC, req.Concurrent, req.Threads, maxInFlight, strings.TrimSpace(req.Proxy) != "")

		// Background UI progress ticker (250 ms).
		tickStop := make(chan struct{})
		tickDone := make(chan struct{})
		go func() {
			defer close(tickDone)
			ticker := time.NewTicker(250 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-tickStop:
					return
				case <-runCtx.Done():
					return
				case <-ticker.C:
					tracker.Emit("正在下载", "内置分块续传引擎下载中（暂停/中断不丢进度）")
				}
			}
		}()

		jobs := make(chan *resolvedMediaFile, len(queue))
		for _, mf := range queue {
			jobs <- mf
		}
		close(jobs)

		workers := max(1, min(req.Concurrent, len(queue)))
		var (
			wg        sync.WaitGroup
			errMu     sync.Mutex
			failedIDs []string
			firstErr  error
		)

		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for mf := range jobs {
					if runCtx.Err() != nil {
						return
					}
					if ferr := downloadSingleMediaFile(runCtx, client.API(), pool, inFlightSem, peer, req, cacheDir, mf, itemByID[mf.MsgID], tracker); ferr != nil {
						if runCtx.Err() != nil || errors.Is(ferr, context.Canceled) {
							return
						}
						errMu.Lock()
						failedIDs = append(failedIDs, strconv.Itoa(mf.MsgID))
						if firstErr == nil {
							firstErr = ferr
						}
						errMu.Unlock()
					}
				}
			}()
		}

		wg.Wait()
		close(tickStop)
		<-tickDone

		if runCtx.Err() != nil {
			return context.Canceled
		}
		if len(failedIDs) > 0 {
			return fmt.Errorf("内置下载引擎有 %d 个媒体下载失败（Message ID %s）：%v", len(failedIDs), strings.Join(failedIDs, ", "), firstErr)
		}
		tracker.Emit("已完成", "全部媒体已完成分块下载并校验写入")
		return nil
	})

	if ctx.Err() != nil || errors.Is(runErr, context.Canceled) {
		return context.Canceled
	}
	return runErr
}

func (d *nativeDownloader) resolveDownloadPeer(ctx context.Context, api *tg.Client, ns string, chatID int64, chatType string) (tg.InputPeerClass, error) {
	if chatID == 0 {
		return nil, takapp.ErrNativeDownloadFallback
	}
	// 1. Fast path: check in-memory and cached online chats for AccessHash.
	if d.online != nil {
		if c, ok := d.online.ChatByID(chatID); ok {
			if p := peerInputFromChat(c); p != nil {
				return p, nil
			}
		}
		if cached := d.online.Cached(ns); cached != nil {
			for _, c := range cached.Chats {
				if c.ID == chatID {
					if p := peerInputFromChat(c); p != nil {
						return p, nil
					}
				}
			}
		}
	}
	// Basic legacy group chats don't require AccessHash.
	if strings.Contains(strings.ToLower(chatType), "private_group") || strings.EqualFold(chatType, "chat") {
		// Wait: Telegram Desktop exports supergroups as "private_supergroup" / "public_supergroup"
		// and basic groups as "private_group". Only try basic InputPeerChat if not found in dialogs.
	}

	// 2. Live dialog scan (folders 0 and 1) to retrieve authoritative InputPeer + AccessHash.
	for _, folder := range []int{0, 1} {
		iter := dialogs.NewQueryBuilder(api).
			GetDialogs().
			BatchSize(100).
			FolderID(folder).
			Iter()
		for iter.Next(ctx) {
			dto, _, ok := mapDialog(iter.Value())
			if !ok {
				continue
			}
			if dto.ID == chatID {
				if p := peerInputFromChat(dto); p != nil {
					return p, nil
				}
			}
		}
		if err := iter.Err(); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
	}

	// 3. Basic group fallback (small legacy groups have no access hash).
	if strings.EqualFold(chatType, "private_group") {
		return &tg.InputPeerChat{ChatID: chatID}, nil
	}
	return nil, takapp.ErrNativeDownloadFallback
}

func fetchMediaLocations(
	ctx context.Context,
	api *tg.Client,
	peer tg.InputPeerClass,
	msgIDs []int,
	itemByID map[int]takapp.NativeDownloadItem,
) (map[int]*resolvedMediaFile, error) {
	out := make(map[int]*resolvedMediaFile, len(msgIDs))
	const batchSize = 100
	for start := 0; start < len(msgIDs); start += batchSize {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		end := min(len(msgIDs), start+batchSize)
		batch := msgIDs[start:end]
		inputIDs := make([]tg.InputMessageClass, 0, len(batch))
		for _, id := range batch {
			inputIDs = append(inputIDs, &tg.InputMessageID{ID: id})
		}
		res, err := getMessagesWithRetry(ctx, api, peer, inputIDs)
		if err != nil {
			return nil, err
		}
		for _, rawMsg := range historyMessages(res) {
			msg, ok := rawMsg.(*tg.Message)
			if !ok || msg == nil {
				continue
			}
			it := itemByID[msg.ID]
			if mf := extractResolvedMedia(msg, it.FileName, it.Kind); mf != nil {
				out[msg.ID] = mf
			}
		}
	}
	return out, nil
}

func getMessagesWithRetry(ctx context.Context, api *tg.Client, peer tg.InputPeerClass, inputIDs []tg.InputMessageClass) (tg.MessagesMessagesClass, error) {
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var (
			res tg.MessagesMessagesClass
			err error
		)
		switch p := peer.(type) {
		case *tg.InputPeerChannel:
			res, err = api.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{
				Channel: &tg.InputChannel{ChannelID: p.ChannelID, AccessHash: p.AccessHash},
				ID:      inputIDs,
			})
		default:
			res, err = api.MessagesGetMessages(ctx, inputIDs)
		}
		if err == nil {
			return res, nil
		}
		lastErr = err
		if retry, werr := waitFlood(ctx, err); retry {
			continue
		} else if werr != err {
			return nil, werr
		}
		select {
		case <-time.After(time.Duration(attempt+1) * time.Second):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, lastErr
}

func extractResolvedMedia(msg *tg.Message, hintName, hintKind string) *resolvedMediaFile {
	if msg == nil || msg.Media == nil {
		return nil
	}
	switch m := msg.Media.(type) {
	case *tg.MessageMediaDocument:
		doc, ok := m.Document.(*tg.Document)
		if !ok || doc == nil {
			return nil
		}
		return resolvedFromDocument(msg.ID, doc, hintName, hintKind)
	case *tg.MessageMediaPhoto:
		photo, ok := m.Photo.(*tg.Photo)
		if !ok || photo == nil {
			return nil
		}
		return resolvedFromPhoto(msg.ID, photo, hintName)
	case *tg.MessageMediaWebPage:
		wp, ok := m.Webpage.(*tg.WebPage)
		if !ok || wp == nil {
			return nil
		}
		if doc, ok := wp.Document.(*tg.Document); ok && doc != nil {
			return resolvedFromDocument(msg.ID, doc, hintName, hintKind)
		}
		if photo, ok := wp.Photo.(*tg.Photo); ok && photo != nil {
			return resolvedFromPhoto(msg.ID, photo, hintName)
		}
	}
	return nil
}

func resolvedFromDocument(msgID int, doc *tg.Document, hintName, hintKind string) *resolvedMediaFile {
	name := ""
	kind := hintKind
	for _, attr := range doc.Attributes {
		switch a := attr.(type) {
		case *tg.DocumentAttributeFilename:
			if strings.TrimSpace(a.FileName) != "" {
				name = strings.TrimSpace(a.FileName)
			}
		case *tg.DocumentAttributeVideo:
			if kind == "" {
				kind = "video"
			}
		case *tg.DocumentAttributeAudio:
			if kind == "" {
				kind = "audio"
			}
		}
	}
	if name == "" {
		name = strings.TrimSpace(hintName)
	}
	if name == "" {
		ext := extFromMime(doc.MimeType)
		if ext == "" {
			switch kind {
			case "video":
				ext = ".mp4"
			case "audio":
				ext = ".ogg"
			case "image":
				ext = ".jpg"
			default:
				ext = ".bin"
			}
		}
		name = fmt.Sprintf("doc_%d%s", msgID, ext)
	} else if filepath.Ext(name) == "" {
		if ext := extFromMime(doc.MimeType); ext != "" {
			name += ext
		}
	}
	if kind == "" {
		kind = "file"
	}
	return &resolvedMediaFile{
		MsgID:    msgID,
		DocID:    doc.ID,
		DCID:     doc.DCID,
		Size:     doc.Size,
		FileName: name,
		Kind:     kind,
		Location: &tg.InputDocumentFileLocation{
			ID:            doc.ID,
			AccessHash:    doc.AccessHash,
			FileReference: doc.FileReference,
		},
	}
}

func resolvedFromPhoto(msgID int, photo *tg.Photo, hintName string) *resolvedMediaFile {
	bestType := ""
	var bestArea int
	var bestSize int64
	for _, raw := range photo.Sizes {
		switch s := raw.(type) {
		case *tg.PhotoSize:
			area := s.W * s.H
			if area >= bestArea {
				bestArea = area
				bestType = s.Type
				bestSize = int64(s.Size)
			}
		case *tg.PhotoSizeProgressive:
			area := s.W * s.H
			if area >= bestArea {
				bestArea = area
				bestType = s.Type
				if len(s.Sizes) > 0 {
					bestSize = int64(s.Sizes[len(s.Sizes)-1])
				}
			}
		}
	}
	if bestType == "" {
		return nil
	}
	name := strings.TrimSpace(hintName)
	if name == "" {
		name = fmt.Sprintf("photo_%d.jpg", msgID)
	} else if filepath.Ext(name) == "" {
		name += ".jpg"
	}
	return &resolvedMediaFile{
		MsgID:    msgID,
		DocID:    photo.ID,
		DCID:     photo.DCID,
		Size:     bestSize,
		IsPhoto:  true,
		FileName: name,
		Kind:     "image",
		Location: &tg.InputPhotoFileLocation{
			ID:            photo.ID,
			AccessHash:    photo.AccessHash,
			FileReference: photo.FileReference,
			ThumbSize:     bestType,
		},
	}
}

func extFromMime(mt string) string {
	mt = strings.TrimSpace(strings.ToLower(mt))
	switch mt {
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	case "video/quicktime":
		return ".mov"
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "audio/ogg":
		return ".ogg"
	case "audio/mpeg":
		return ".mp3"
	case "audio/mp4":
		return ".m4a"
	case "application/x-tgsticker":
		return ".tgs"
	}
	if exts, err := mime.ExtensionsByType(mt); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ""
}

func downloadSingleMediaFile(
	ctx context.Context,
	mainAPI *tg.Client,
	pool *nativeDCPool,
	inFlightSem chan struct{},
	peer tg.InputPeerClass,
	req takapp.NativeDownloadRequest,
	cacheDir string,
	mf *resolvedMediaFile,
	origItem takapp.NativeDownloadItem,
	tracker *nativeProgressTracker,
) error {
	finalName := finalMediaFileName(req.ChatID, mf.MsgID, mf.FileName, filepath.Ext(mf.FileName))
	// Photos on Telegram can have 1-3 byte metadata size drift (PhotoSize.Size vs
	// actual JPEG payload), so download photos as clean sequential streams while
	// documents/videos use exact 512 KB chunk-bitmap resume.
	partSize := mf.Size
	if mf.IsPhoto {
		partSize = 0
	}
	pf, err := openPartFile(cacheDir, req.ChatID, mf.MsgID, mf.DocID, partSize, finalName)
	if err != nil {
		return fmt.Errorf("打开缓存分片文件失败: %w", err)
	}

	displayName := mf.FileName
	if displayName == "" {
		displayName = finalName
	}
	tracker.StartFile(mf.MsgID, displayName, mf.Kind, mf.Size, pf.ResumedBytes())

	// Location & DC state shared across chunk workers of this file (mutable on
	// FILE_REFERENCE_EXPIRED or FILE_MIGRATE_X).
	var (
		locMu   sync.RWMutex
		curLoc  = mf.Location
		curDC   = mf.DCID
		refSync sync.Mutex
		lastRef time.Time
	)

	getLocDC := func() (tg.InputFileLocationClass, int) {
		locMu.RLock()
		defer locMu.RUnlock()
		return curLoc, curDC
	}

	refreshLocation := func() error {
		refSync.Lock()
		defer refSync.Unlock()
		if time.Since(lastRef) < 2*time.Second {
			return nil
		}
		refreshed, rerr := fetchMediaLocations(ctx, mainAPI, peer, []int{mf.MsgID}, map[int]takapp.NativeDownloadItem{mf.MsgID: origItem})
		if rerr != nil {
			return rerr
		}
		next := refreshed[mf.MsgID]
		if next == nil || next.Location == nil {
			return errors.New("消息或媒体已被删除，无法刷新文件引用")
		}
		locMu.Lock()
		curLoc = next.Location
		if next.DCID > 0 {
			curDC = next.DCID
		}
		locMu.Unlock()
		lastRef = time.Now()
		return nil
	}

	fetchChunk := func(chunkCtx context.Context, offset int64, limit int) ([]byte, error) {
		maxAttempts := max(4, min(6, req.MaxRetries+2))
		chunkTimeout := 25 * time.Second
		if req.StallSec > 0 {
			sec := req.StallSec / 2
			if sec < 15 {
				sec = 15
			}
			if sec > 30 {
				sec = 30
			}
			chunkTimeout = time.Duration(sec) * time.Second
		}

		var lastErr error
		for attempt := 0; attempt < maxAttempts; attempt++ {
			if chunkCtx.Err() != nil {
				return nil, chunkCtx.Err()
			}
			loc, dc := getLocDC()
			api, gen, aerr := pool.API(chunkCtx, dc)
			if aerr != nil {
				lastErr = aerr
				log.Printf("native-dl: msg=%d dc=%d offset=%d attempt=%d pool.API err: %v", mf.MsgID, dc, offset, attempt+1, aerr)
				tracker.SetDetail(fmt.Sprintf("DC %d 连接重试（%d/%d）：%v", dc, attempt+1, maxAttempts, aerr))
				select {
				case <-time.After(time.Duration(min(5, attempt+1)) * time.Second):
					continue
				case <-chunkCtx.Done():
					return nil, chunkCtx.Err()
				}
			}

			if inFlightSem != nil {
				select {
				case inFlightSem <- struct{}{}:
				case <-chunkCtx.Done():
					return nil, chunkCtx.Err()
				}
			}
			reqCtx, cancel := context.WithTimeout(chunkCtx, chunkTimeout)
			res, uerr := api.UploadGetFile(reqCtx, &tg.UploadGetFileRequest{
				Precise:      true,
				CDNSupported: false,
				Location:     loc,
				Offset:       offset,
				Limit:        limit,
			})
			cancel()
			if inFlightSem != nil {
				<-inFlightSem
			}

			if uerr == nil {
				pool.ReportSuccess(dc, gen)
				switch f := res.(type) {
				case *tg.UploadFile:
					return f.Bytes, nil
				case *tg.UploadFileCDNRedirect:
					// Rarely returned when CDNSupported=false, handle defensively.
					return nil, fmt.Errorf("Telegram 返回了 CDN 重定向（DC %d）", f.DCID)
				default:
					return nil, fmt.Errorf("未知的 UploadGetFile 返回类型 %T", res)
				}
			}
			lastErr = uerr
			log.Printf("native-dl: msg=%d dc=%d gen=%d offset=%d attempt=%d/%d upload.getFile err: %v",
				mf.MsgID, dc, gen, offset, attempt+1, maxAttempts, uerr)

			if chunkCtx.Err() != nil {
				return nil, chunkCtx.Err()
			}
			if errors.Is(uerr, context.DeadlineExceeded) {
				pool.ReportTimeout(dc, gen)
			}
			// Handle FILE_MIGRATE_X transparently.
			if rpcErr, ok := tgerr.As(uerr); ok {
				if strings.HasPrefix(rpcErr.Type, "FILE_MIGRATE") && rpcErr.Argument > 0 {
					locMu.Lock()
					curDC = rpcErr.Argument
					locMu.Unlock()
					continue
				}
				if strings.Contains(rpcErr.Type, "FILE_REFERENCE") {
					if rerr := refreshLocation(); rerr != nil {
						return nil, rerr
					}
					continue
				}
				if rpcErr.Type == "OFFSET_INVALID" || rpcErr.Type == "LIMIT_INVALID" {
					return nil, uerr
				}
			}
			if retry, werr := waitFlood(chunkCtx, uerr); retry {
				tracker.SetDetail(fmt.Sprintf("Telegram 限流等待后重试（msg %d）", mf.MsgID))
				continue
			} else if werr != uerr {
				return nil, werr
			}

			tracker.SetDetail(fmt.Sprintf("分块重试中（msg %d · DC %d · %d/%d）：%v", mf.MsgID, dc, attempt+1, maxAttempts, uerr))
			backoff := time.Duration(min(6, 1<<uint(min(attempt, 3)))) * time.Second
			select {
			case <-time.After(backoff):
			case <-chunkCtx.Done():
				return nil, chunkCtx.Err()
			}
		}
		return nil, lastErr
	}

	var dlErr error
	if !mf.IsPhoto && mf.Size > 0 {
		// Known-size document/video: chunk-bitmap multi-threaded download (true resume!).
		missing := pf.MissingChunks()
		if len(missing) > 0 {
			chunkJobs := make(chan int, len(missing))
			for _, idx := range missing {
				chunkJobs <- idx
			}
			close(chunkJobs)

			threads := max(1, min(req.Threads, len(missing)))
			if mf.Size <= nativeChunkSize {
				threads = 1
			}
			fileCtx, fileCancel := context.WithCancel(ctx)
			defer fileCancel()

			var (
				cwg      sync.WaitGroup
				cErrMu   sync.Mutex
				firstErr error
			)
			for t := 0; t < threads; t++ {
				cwg.Add(1)
				go func() {
					defer cwg.Done()
					for idx := range chunkJobs {
						if fileCtx.Err() != nil {
							return
						}
						offset := int64(idx) * int64(nativeChunkSize)
						data, ferr := fetchChunk(fileCtx, offset, nativeChunkSize)
						if ferr != nil {
							cErrMu.Lock()
							if firstErr == nil {
								firstErr = ferr
							}
							cErrMu.Unlock()
							fileCancel()
							return
						}
						expected := chunkExpectedLen(idx, nativeChunkSize, mf.Size)
						if int64(len(data)) > expected {
							data = data[:expected]
						}
						if werr := pf.WriteChunk(idx, data); werr != nil {
							cErrMu.Lock()
							if firstErr == nil {
								firstErr = werr
							}
							cErrMu.Unlock()
							fileCancel()
							return
						}
						tracker.AddBytes(mf.MsgID, int64(len(data)))
					}
				}()
			}
			cwg.Wait()
			dlErr = firstErr
		}
	} else {
		// Unknown-size photo/file: sequential 512 KB stream until EOF.
		var offset int64
		for {
			if ctx.Err() != nil {
				dlErr = ctx.Err()
				break
			}
			data, ferr := fetchChunk(ctx, offset, nativeChunkSize)
			if ferr != nil {
				dlErr = ferr
				break
			}
			if len(data) == 0 {
				break
			}
			if werr := pf.WriteSequential(offset, data); werr != nil {
				dlErr = werr
				break
			}
			offset += int64(len(data))
			tracker.AddBytes(mf.MsgID, int64(len(data)))
			if len(data) < nativeChunkSize {
				break
			}
		}
	}

	if dlErr != nil || ctx.Err() != nil {
		// Preserve .part + .part.meta on disk when any progress was made so resume
		// picks up at exact chunk; discard 0-byte debris to keep dl-cache clean.
		doneNow := pf.DoneBytes()
		if doneNow > 0 {
			_ = pf.ClosePreserve()
		} else {
			_ = pf.CloseAndDiscard()
		}
		tracker.AbortFile(mf.MsgID, doneNow)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Printf("native-dl: msg=%d (%s) failed after %d bytes: %v", mf.MsgID, displayName, doneNow, dlErr)
		return dlErr
	}

	tracker.SetFileStage(mf.MsgID, "正在写入档案库")
	if _, err := pf.CommitToMediaDir(ctx, req.MediaDir, finalName); err != nil {
		_ = pf.ClosePreserve()
		tracker.AbortFile(mf.MsgID, pf.DoneBytes())
		return err
	}
	tracker.FinishFile(mf.MsgID, pf.DoneBytes())
	return nil
}
