package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"mime"
	"net"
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
	proxyResolver     func() string
	peerMu            sync.Mutex
	peerCache         map[string]tg.InputPeerClass
	poolMu            sync.Mutex
	activePool        *nativeConnPool
}

func newNativeDownloader(online *OnlineService) *nativeDownloader {
	return &nativeDownloader{
		online:    online,
		peerCache: make(map[string]tg.InputPeerClass),
	}
}

// SetProxyResolver registers a live proxy URL getter so every MTProto TCP dial
// (including worker respawns after Mihomo restarts on a new port) always uses
// the latest active proxy endpoint instead of a stale port snapshot.
func (d *nativeDownloader) SetProxyResolver(fn func() string) {
	d.poolMu.Lock()
	d.proxyResolver = fn
	d.poolMu.Unlock()
}

func (d *nativeDownloader) currentProxy(fallback string) string {
	d.poolMu.Lock()
	fn := d.proxyResolver
	d.poolMu.Unlock()
	if fn != nil {
		return strings.TrimSpace(fn())
	}
	return strings.TrimSpace(fallback)
}

func dynamicProxyDialer(resolve func() string) dcs.DialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		raw := ""
		if resolve != nil {
			raw = strings.TrimSpace(resolve())
		}
		return proxyDialer(raw)(ctx, network, addr)
	}
}

func (d *nativeDownloader) setActivePool(p *nativeConnPool) {
	d.poolMu.Lock()
	d.activePool = p
	d.poolMu.Unlock()
}

func (d *nativeDownloader) clearActivePool(p *nativeConnPool) {
	d.poolMu.Lock()
	if d.activePool == p {
		d.activePool = nil
	}
	d.poolMu.Unlock()
}

// NotifyProxySwitched recycles all active MTProto download sockets so ongoing
// chunk transfers immediately reconnect through the newly selected proxy node
// instead of hanging at 0 B/s on stale sockets.
func (d *nativeDownloader) NotifyProxySwitched() {
	d.poolMu.Lock()
	p := d.activePool
	d.poolMu.Unlock()
	if p != nil {
		p.RecycleAll("proxy-switch")
	}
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

const (
	// Strictly cap in-flight 512 KB upload.getFile RPCs per TCP connection to 2
	// (= 1 MB pipelined). Higher per-socket depth causes severe TCP head-of-line
	// blocking on high-RTT proxies and triggers gotd retryUntilAck storms.
	maxInFlightPerHomeSocket = 2
	maxForeignSlotsPerDC     = 4
)

type nativeHomeSlot struct {
	id        int
	client    *telegram.Client
	api       *tg.Client
	cancel    context.CancelFunc
	sem       chan struct{}
	inFlight  atomic.Int32
	timeouts  atomic.Int32
	dead      atomic.Bool
	coolUntil atomic.Int64 // unix nanos; brief cooldown after timeout/retryUntilAck
}

type nativeForeignSlot struct {
	dcID     int
	gen      uint64
	invoker  telegram.CloseInvoker
	api      *tg.Client
	sem      chan struct{}
	timeouts atomic.Int32
	closed   atomic.Bool
}

type nativeLease struct {
	api       *tg.Client
	dc        int
	gen       uint64
	slotID    int
	released  atomic.Bool
	onRelease func()
	onSuccess func()
	onTimeout func()
}

func (l *nativeLease) Release() {
	if l != nil && l.released.CompareAndSwap(false, true) && l.onRelease != nil {
		l.onRelease()
	}
}

func (l *nativeLease) ReportSuccess() {
	if l != nil && l.onSuccess != nil {
		l.onSuccess()
	}
}

func (l *nativeLease) ReportTimeout() {
	if l != nil && l.onTimeout != nil {
		l.onTimeout()
	}
}

type nativeForeignOpener func(ctx context.Context, dcID int, slotIdx int) (telegram.CloseInvoker, error)

// nativeConnPool distributes upload.getFile RPCs across N independent MTProto
// TCP connections (separate telegram.Client instances for Home DC and separate
// 1-connection pools for Foreign DCs). This achieves full multi-socket
// bandwidth (matching tdl) while completely eliminating both single-socket TCP
// head-of-line blocking AND gotd pool.DC slot-leak / zombie-reuse bugs.
type nativeConnPool struct {
	homeDC        int
	foreignCap    int
	initTimeout   time.Duration
	foreignOpener nativeForeignOpener

	mu            sync.RWMutex
	homeSlots     []*nativeHomeSlot
	clients       []*telegram.Client
	foreign       map[int][]*nativeForeignSlot
	spawnHome     func()
	targetWorkers int
	nextHomeID    atomic.Int64
	foreignGen    atomic.Uint64
	rr            atomic.Uint64

	epochMu     sync.RWMutex
	epochCtx    context.Context
	epochCancel context.CancelFunc

	floodMu     sync.Mutex
	floodUntil  map[int]time.Time
	floodStreak map[int]int

	foreignInitMu sync.Mutex
	notify        chan struct{}
}

func newNativeConnPool(homeDC int, primary *telegram.Client, foreignCap int) *nativeConnPool {
	p := newNativeConnPoolWithOpener(homeDC, foreignCap, nil)
	p.foreignOpener = p.openForeignViaClients
	if primary != nil {
		p.AddHomeClient(primary)
	}
	return p
}

func newNativeConnPoolWithOpener(homeDC int, foreignCap int, opener nativeForeignOpener) *nativeConnPool {
	if foreignCap < 2 {
		foreignCap = 2
	}
	if foreignCap > maxForeignSlotsPerDC {
		foreignCap = maxForeignSlotsPerDC
	}
	epochCtx, epochCancel := context.WithCancel(context.Background())
	return &nativeConnPool{
		homeDC:        homeDC,
		foreignCap:    foreignCap,
		initTimeout:   20 * time.Second,
		foreignOpener: opener,
		foreign:       make(map[int][]*nativeForeignSlot),
		epochCtx:      epochCtx,
		epochCancel:   epochCancel,
		notify:        make(chan struct{}, 64),
	}
}

func (p *nativeConnPool) SetHomeSpawner(fn func()) {
	p.mu.Lock()
	p.spawnHome = fn
	p.mu.Unlock()
}

func (p *nativeConnPool) SetTargetWorkers(n int) {
	if n < 0 {
		n = 0
	}
	p.mu.Lock()
	p.targetWorkers = n
	p.mu.Unlock()
}

func (p *nativeConnPool) EpochContext() context.Context {
	p.epochMu.RLock()
	ctx := p.epochCtx
	p.epochMu.RUnlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (p *nativeConnPool) rotateEpoch() {
	p.epochMu.Lock()
	oldCancel := p.epochCancel
	p.epochCtx, p.epochCancel = context.WithCancel(context.Background())
	p.epochMu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}
}

func (p *nativeConnPool) signal() {
	select {
	case p.notify <- struct{}{}:
	default:
	}
}

func (p *nativeConnPool) AddHomeClient(c *telegram.Client) {
	p.AddHomeClientWithCancel(c, nil)
}

func (p *nativeConnPool) AddHomeClientWithCancel(c *telegram.Client, cancel context.CancelFunc) *nativeHomeSlot {
	if c == nil {
		return nil
	}
	id := int(p.nextHomeID.Add(1))
	slot := &nativeHomeSlot{
		id:     id,
		client: c,
		api:    c.API(),
		cancel: cancel,
		sem:    make(chan struct{}, maxInFlightPerHomeSocket),
	}
	p.mu.Lock()
	p.clients = append(p.clients, c)
	p.homeSlots = append(p.homeSlots, slot)
	count := len(p.homeSlots)
	p.mu.Unlock()
	log.Printf("native-dl: home DC %d connection slot #%d ready (total=%d)", p.homeDC, id, count)
	p.signal()
	return slot
}

func (p *nativeConnPool) AddHomeAPI(api *tg.Client) {
	p.AddHomeAPIWithCancel(api, nil)
}

func (p *nativeConnPool) AddHomeAPIWithCancel(api *tg.Client, cancel context.CancelFunc) {
	if api == nil {
		return
	}
	id := int(p.nextHomeID.Add(1))
	p.mu.Lock()
	p.homeSlots = append(p.homeSlots, &nativeHomeSlot{
		id:     id,
		api:    api,
		cancel: cancel,
		sem:    make(chan struct{}, maxInFlightPerHomeSocket),
	})
	p.mu.Unlock()
	p.signal()
}

func (p *nativeConnPool) evictHomeSlot(target *nativeHomeSlot, respawn bool) {
	if target == nil || !target.dead.CompareAndSwap(false, true) {
		return
	}
	p.mu.Lock()
	keptSlots := make([]*nativeHomeSlot, 0, len(p.homeSlots))
	for _, s := range p.homeSlots {
		if s != target {
			keptSlots = append(keptSlots, s)
		}
	}
	p.homeSlots = keptSlots
	if target.client != nil {
		keptClients := make([]*telegram.Client, 0, len(p.clients))
		for _, c := range p.clients {
			if c != target.client {
				keptClients = append(keptClients, c)
			}
		}
		p.clients = keptClients
	}
	spawner := p.spawnHome
	p.mu.Unlock()

	log.Printf("native-dl: recycling stalled home DC %d slot #%d", p.homeDC, target.id)
	if target.cancel != nil {
		target.cancel()
	}
	p.signal()
	if respawn && spawner != nil {
		go spawner()
	}
}

// RecycleAll drops all recyclable home & foreign connections and rotates the
// request epoch so in-flight RPCs abort immediately and reconnect over the new route.
func (p *nativeConnPool) RecycleAll(reason string) {
	p.rotateEpoch()

	p.mu.Lock()
	var toCancel []context.CancelFunc
	keptSlots := make([]*nativeHomeSlot, 0, len(p.homeSlots))
	keptClients := make([]*telegram.Client, 0, len(p.clients))
	respawnCount := 0
	coolUntil := time.Now().Add(12 * time.Second).UnixNano()
	for _, s := range p.homeSlots {
		if s.cancel != nil {
			if s.dead.CompareAndSwap(false, true) {
				toCancel = append(toCancel, s.cancel)
				respawnCount++
			}
			continue
		}
		// Primary slot cannot be canceled without ending Download(); cool it
		// while freshly spawned workers take over on the new proxy node/port.
		s.coolUntil.Store(coolUntil)
		s.timeouts.Store(0)
		keptSlots = append(keptSlots, s)
		if s.client != nil {
			keptClients = append(keptClients, s.client)
		}
	}
	if p.targetWorkers > respawnCount {
		respawnCount = p.targetWorkers
	}
	p.homeSlots = keptSlots
	p.clients = keptClients

	var foreignToClose []*nativeForeignSlot
	for dc, list := range p.foreign {
		foreignToClose = append(foreignToClose, list...)
		delete(p.foreign, dc)
	}
	spawner := p.spawnHome
	p.mu.Unlock()

	log.Printf("native-dl: RecycleAll(%s): canceled %d home workers, closed %d foreign slots, respawning %d",
		reason, len(toCancel), len(foreignToClose), respawnCount)

	for _, cancel := range toCancel {
		cancel()
	}
	for _, s := range foreignToClose {
		if s != nil && s.closed.CompareAndSwap(false, true) && s.invoker != nil {
			go func(inv telegram.CloseInvoker) { _ = inv.Close() }(s.invoker)
		}
	}
	p.signal()
	if spawner != nil && respawnCount > 0 {
		for i := 0; i < respawnCount; i++ {
			delay := time.Duration(i) * 80 * time.Millisecond
			go func(d time.Duration) {
				if d > 0 {
					time.Sleep(d)
				}
				spawner()
			}(delay)
		}
	}
}

func (p *nativeConnPool) HomeSlotCount() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.homeSlots)
}

func (p *nativeConnPool) openForeignViaClients(ctx context.Context, dcID int, slotIdx int) (telegram.CloseInvoker, error) {
	p.mu.RLock()
	var client *telegram.Client
	if len(p.clients) > 0 {
		client = p.clients[slotIdx%len(p.clients)]
	}
	p.mu.RUnlock()
	if client == nil {
		return nil, errors.New("没有可用的 Telegram 主连接用于建立跨 DC 通道")
	}
	// Always use max=1 per slot so gotd pool.DC never hits multi-conn checkout
	// slot leaks; parallelism comes from opening multiple independent slots.
	return client.DC(ctx, dcID, 1)
}

// RecordFloodWait records a shared per-DC cooldown with progressive extra
// backoff so concurrent workers back off together instead of repeatedly
// triggering FLOOD_WAIT on the same DC.
func (p *nativeConnPool) RecordFloodWait(dcID int, wait time.Duration) {
	if p == nil || wait <= 0 {
		return
	}
	if dcID <= 0 {
		dcID = p.homeDC
	}
	if wait < time.Second {
		wait = time.Second
	}
	p.floodMu.Lock()
	if p.floodUntil == nil {
		p.floodUntil = make(map[int]time.Time)
	}
	if p.floodStreak == nil {
		p.floodStreak = make(map[int]int)
	}
	streak := p.floodStreak[dcID] + 1
	p.floodStreak[dcID] = streak
	extra := time.Duration(min(5, streak)) * time.Second
	until := time.Now().Add(wait + extra)
	if until.After(p.floodUntil[dcID]) {
		p.floodUntil[dcID] = until
	}
	p.floodMu.Unlock()
}

// RecordFloodSuccess resets the consecutive FLOOD_WAIT streak for dcID after a
// request completes normally.
func (p *nativeConnPool) RecordFloodSuccess(dcID int) {
	if p == nil {
		return
	}
	if dcID <= 0 {
		dcID = p.homeDC
	}
	p.floodMu.Lock()
	if len(p.floodStreak) > 0 {
		delete(p.floodStreak, dcID)
	}
	p.floodMu.Unlock()
}

// WaitFloodCooldown waits until any active shared cooldown for dcID expires.
func (p *nativeConnPool) WaitFloodCooldown(ctx context.Context, dcID int) error {
	if p == nil {
		return nil
	}
	if dcID <= 0 {
		dcID = p.homeDC
	}
	for {
		p.floodMu.Lock()
		until := p.floodUntil[dcID]
		p.floodMu.Unlock()
		remaining := time.Until(until)
		if remaining <= 0 {
			return nil
		}
		timer := time.NewTimer(remaining)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
}

func (p *nativeConnPool) Acquire(ctx context.Context, dcID int) (*nativeLease, error) {
	targetDC := dcID
	if targetDC <= 0 || (p.homeDC > 0 && targetDC == p.homeDC) {
		return p.acquireHome(ctx)
	}
	return p.acquireForeign(ctx, targetDC)
}

func (p *nativeConnPool) acquireHome(ctx context.Context) (*nativeLease, error) {
	waitStarted := time.Now()
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		p.mu.RLock()
		slots := p.homeSlots
		targetWorkers := p.targetWorkers
		p.mu.RUnlock()

		if len(slots) > 0 {
			nowNano := time.Now().UnixNano()
			start := int(p.rr.Add(1) % uint64(len(slots)))
			var best *nativeHomeSlot
			bestLoad := int32(1 << 30)
			// When workers are respawning (e.g. immediately after a proxy switch),
			// avoid falling back to a cooled-down primary slot during the first 2.5s
			// so chunks land on the brand-new sockets instead of blocking on a dead
			// waitSession socket for 25s.
			allowCooledFallback := targetWorkers == 0 || time.Since(waitStarted) >= 2500*time.Millisecond
			maxPass := 1
			if allowCooledFallback {
				maxPass = 2
			}
			// Pass 0: prefer healthy (non-cooled-down) slot with lowest in-flight load.
			for pass := 0; pass < maxPass && best == nil; pass++ {
				for i := 0; i < len(slots); i++ {
					s := slots[(start+i)%len(slots)]
					if s.dead.Load() {
						continue
					}
					if pass == 0 && s.coolUntil.Load() > nowNano {
						continue
					}
					load := s.inFlight.Load()
					if load < maxInFlightPerHomeSocket && load < bestLoad {
						best = s
						bestLoad = load
					}
				}
			}
			if best != nil {
				select {
				case best.sem <- struct{}{}:
					if best.dead.Load() {
						<-best.sem
						continue
					}
					best.inFlight.Add(1)
					slot := best
					return &nativeLease{
						api:    slot.api,
						dc:     p.homeDC,
						gen:    0,
						slotID: slot.id,
						onRelease: func() {
							slot.inFlight.Add(-1)
							<-slot.sem
							p.signal()
						},
						onSuccess: func() {
							slot.coolUntil.Store(0)
							slot.timeouts.Store(0)
						},
						onTimeout: func() {
							// Briefly cool down a slow/stalled socket so the retry
							// immediately picks a healthy sibling TCP connection.
							n := slot.timeouts.Add(1)
							if slot.cancel != nil {
								slot.coolUntil.Store(time.Now().Add(3 * time.Second).UnixNano())
								if n >= 2 {
									p.evictHomeSlot(slot, true)
								}
							} else {
								cool := 5 * time.Second
								if n >= 2 {
									cool = 15 * time.Second
								}
								slot.coolUntil.Store(time.Now().Add(cool).UnixNano())
							}
						},
					}, nil
				default:
				}
			}
		}

		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-p.notify:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (p *nativeConnPool) acquireForeign(ctx context.Context, dcID int) (*nativeLease, error) {
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// 1. Try grabbing any already-open free foreign slot for dcID.
		p.mu.RLock()
		slots := append([]*nativeForeignSlot(nil), p.foreign[dcID]...)
		p.mu.RUnlock()

		if len(slots) > 0 {
			start := int(p.rr.Add(1) % uint64(len(slots)))
			for i := 0; i < len(slots); i++ {
				s := slots[(start+i)%len(slots)]
				if s.closed.Load() {
					continue
				}
				select {
				case s.sem <- struct{}{}:
					if s.closed.Load() {
						<-s.sem
						continue
					}
					slot := s
					return p.wrapForeignLease(slot), nil
				default:
				}
			}
		}

		// 2. All existing slots are busy (or none exist yet): grow up to foreignCap.
		if len(slots) < p.foreignCap {
			slot, err := p.openForeignSlot(ctx, dcID)
			if err != nil {
				if len(slots) == 0 {
					return nil, err
				}
				// Existing slots are alive; wait for one to free up rather than failing.
			} else if slot != nil {
				select {
				case slot.sem <- struct{}{}:
					return p.wrapForeignLease(slot), nil
				default:
				}
			}
		}

		timer := time.NewTimer(30 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-p.notify:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (p *nativeConnPool) openForeignSlot(ctx context.Context, dcID int) (*nativeForeignSlot, error) {
	p.foreignInitMu.Lock()
	defer p.foreignInitMu.Unlock()

	p.mu.RLock()
	curLen := len(p.foreign[dcID])
	p.mu.RUnlock()
	if curLen >= p.foreignCap {
		return nil, nil
	}
	if p.foreignOpener == nil {
		return nil, errors.New("foreign DC opener not configured")
	}

	timeout := p.initTimeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	initCtx, cancel := context.WithTimeout(ctx, timeout)
	inv, err := p.foreignOpener(initCtx, dcID, curLen)
	cancel()
	if err != nil {
		log.Printf("native-dl: open foreign DC %d slot #%d failed: %v", dcID, curLen, err)
		return nil, err
	}

	gen := p.foreignGen.Add(1)
	slot := &nativeForeignSlot{
		dcID:    dcID,
		gen:     gen,
		invoker: inv,
		api:     tg.NewClient(inv),
		sem:     make(chan struct{}, 1),
	}
	p.mu.Lock()
	p.foreign[dcID] = append(p.foreign[dcID], slot)
	total := len(p.foreign[dcID])
	p.mu.Unlock()
	log.Printf("native-dl: opened foreign DC %d slot gen=%d (total=%d/%d)", dcID, gen, total, p.foreignCap)
	p.signal()
	return slot, nil
}

func (p *nativeConnPool) wrapForeignLease(slot *nativeForeignSlot) *nativeLease {
	return &nativeLease{
		api:    slot.api,
		dc:     slot.dcID,
		gen:    slot.gen,
		slotID: int(slot.gen),
		onRelease: func() {
			<-slot.sem
			p.signal()
		},
		onSuccess: func() {
			slot.timeouts.Store(0)
		},
		onTimeout: func() {
			if slot.timeouts.Add(1) >= 2 && slot.closed.CompareAndSwap(false, true) {
				p.evictForeignSlot(slot)
			}
		},
	}
}

func (p *nativeConnPool) evictForeignSlot(target *nativeForeignSlot) {
	p.mu.Lock()
	list := p.foreign[target.dcID]
	kept := list[:0]
	for _, s := range list {
		if s.gen != target.gen {
			kept = append(kept, s)
		}
	}
	if len(kept) == 0 {
		delete(p.foreign, target.dcID)
	} else {
		p.foreign[target.dcID] = kept
	}
	p.mu.Unlock()
	log.Printf("native-dl: recycling stalled foreign DC %d slot gen=%d", target.dcID, target.gen)
	p.signal()
	if target.invoker != nil {
		go func() { _ = target.invoker.Close() }()
	}
}

func (p *nativeConnPool) Close() {
	p.mu.Lock()
	var toClose []*nativeForeignSlot
	for dc, list := range p.foreign {
		toClose = append(toClose, list...)
		delete(p.foreign, dc)
	}
	p.mu.Unlock()
	for _, s := range toClose {
		if s != nil && s.closed.CompareAndSwap(false, true) && s.invoker != nil {
			_ = s.invoker.Close()
		}
	}
}

type speedSample struct {
	at    time.Time
	bytes int64
}

type activeFileState struct {
	msgID     int
	name      string
	kind      string
	expected  int64
	resumed   int64
	doneBytes int64
	startedAt time.Time
	samples   []speedSample
	stageNote string
}

type nativeProgressTracker struct {
	mu             sync.Mutex
	emitMu         sync.Mutex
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
			ElapsedMs:   max(1, elapsed.Milliseconds()),
			Done:        true,
		}}, t.completed...)
	}
	t.mu.Unlock()
}

func (t *nativeProgressTracker) AbortFile(msgID int, preservedBytes int64, keepActive bool) {
	t.mu.Lock()
	if !keepActive {
		delete(t.active, msgID)
		if preservedBytes > 0 {
			t.preResumed[msgID] = preservedBytes
		}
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
	t.emitMu.Lock()
	defer t.emitMu.Unlock()
	now := time.Now()
	netNow := t.netBytes.Load()

	t.mu.Lock()
	t.globalSamples = append(t.globalSamples, speedSample{at: now, bytes: netNow})
	cutoff := now.Add(-3500 * time.Millisecond)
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
		if dt := last.at.Sub(first.at).Seconds(); dt > 0 && (dt >= 0.2 || t.doneFiles > 0) {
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
			fCutoff := now.Add(-4000 * time.Millisecond)
			startIdx := 0
			for startIdx < len(st.samples)-1 && st.samples[startIdx].at.Before(fCutoff) {
				startIdx++
			}
			first := st.samples[startIdx]
			last := st.samples[len(st.samples)-1]
			// Use real elapsed span up to now so a quiet file decays smoothly
			// instead of freezing at an old burst value.
			dt := now.Sub(first.at).Seconds()
			if dt > 0 && now.Sub(last.at) <= 4500*time.Millisecond {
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
	// A burst of small files can finish between two ticks. Trim only after
	// handing the whole burst to the task's persistent completion history.
	if len(t.completed) > 50 {
		t.completed = t.completed[:50:50]
	}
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

	// Prioritize items that already have partial .part progress on disk so
	// resuming a paused task immediately continues the exact paused files first.
	orderedItems := make([]takapp.NativeDownloadItem, len(req.Items))
	copy(orderedItems, req.Items)
	resumedMap := make(map[int]int64, len(orderedItems))
	for _, it := range orderedItems {
		if rb := peekPartResumedBytes(cacheDir, req.ChatID, it.MsgID); rb > 0 {
			resumedMap[it.MsgID] = rb
		}
	}
	sort.SliceStable(orderedItems, func(i, j int) bool {
		ri := resumedMap[orderedItems[i].MsgID] > 0
		rj := resumedMap[orderedItems[j].MsgID] > 0
		if ri != rj {
			return ri
		}
		return orderedItems[i].MsgID < orderedItems[j].MsgID
	})

	appID, appHash := appCredentials(appType)
	dialFn := dynamicProxyDialer(func() string { return d.currentProxy(req.Proxy) })
	newClient := func() (*telegram.Client, error) {
		st := &session.StorageMemory{}
		if err := st.StoreSession(ctx, blob); err != nil {
			return nil, err
		}
		return telegram.NewClient(appID, appHash, telegram.Options{
			SessionStorage: st,
			Resolver:       dcs.Plain(dcs.PlainOptions{Dial: dialFn}),
			NoUpdates:      true,
			DialTimeout:    12 * time.Second,
			RetryInterval:  5 * time.Second,
			MaxRetries:     4,
		}), nil
	}

	primaryClient, err := newClient()
	if err != nil {
		return err
	}
	_ = storage

	poolSize := min(8, max(4, req.Concurrent*2))
	if len(orderedItems) == 1 && orderedItems[0].ExpectedSize > 0 && orderedItems[0].ExpectedSize <= 2*nativeChunkSize {
		poolSize = 1
	}

	runErr := primaryClient.Run(ctx, func(runCtx context.Context) error {
		tStart := time.Now()
		homeDC := primaryClient.Config().ThisDC
		connPool := newNativeConnPool(homeDC, primaryClient, min(maxForeignSlotsPerDC, max(2, poolSize/2)))
		defer connPool.Close()
		d.setActivePool(connPool)
		defer d.clearActivePool(connPool)

		// Spin up additional independent TCP worker clients in parallel right away
		// (staggered slightly) so multi-connection bandwidth ramps to full speed
		// within ~1 second without delaying initial file start. Each worker owns
		// a dedicated cancellable context so stalled sockets or proxy switches can
		// immediately tear down and respawn clean TCP connections.
		poolCtx, poolCancel := context.WithCancel(runCtx)
		var poolWG sync.WaitGroup
		defer func() {
			poolCancel()
			poolWG.Wait()
		}()
		spawnWorker := func() {
			if poolCtx.Err() != nil {
				return
			}
			poolWG.Add(1)
			go func() {
				defer poolWG.Done()
				// Retry connecting across brief Mihomo restarts / port rebinds so
				// a transient proxy switch never permanently shrinks the worker pool.
				backoffs := []time.Duration{350 * time.Millisecond, 700 * time.Millisecond, 1200 * time.Millisecond, 2 * time.Second, 3 * time.Second}
				for attempt := 0; attempt < 8; attempt++ {
					if poolCtx.Err() != nil {
						return
					}
					slotCtx, slotCancel := context.WithCancel(poolCtx)
					wc, werr := newClient()
					if werr != nil {
						slotCancel()
						return
					}
					var addedSlot *nativeHomeSlot
					runWorkerErr := wc.Run(slotCtx, func(wCtx context.Context) error {
						addedSlot = connPool.AddHomeClientWithCancel(wc, slotCancel)
						<-wCtx.Done()
						return nil
					})
					explicitlyCanceled := slotCtx.Err() != nil
					slotCancel()
					if addedSlot != nil && !explicitlyCanceled {
						connPool.evictHomeSlot(addedSlot, false)
					}
					if explicitlyCanceled || poolCtx.Err() != nil {
						return
					}
					log.Printf("native-dl: home worker dial/run ended (attempt %d/8, proxy=%q): %v",
						attempt+1, d.currentProxy(req.Proxy), runWorkerErr)
					delay := backoffs[min(attempt, len(backoffs)-1)]
					select {
					case <-time.After(delay):
					case <-poolCtx.Done():
						return
					}
				}
			}()
		}
		connPool.SetTargetWorkers(max(0, poolSize-1))
		connPool.SetHomeSpawner(spawnWorker)
		for s := 1; s < poolSize; s++ {
			workerIdx := s
			poolWG.Add(1)
			go func() {
				defer poolWG.Done()
				if workerIdx > 1 {
					select {
					case <-time.After(time.Duration(workerIdx-1) * 120 * time.Millisecond):
					case <-poolCtx.Done():
						return
					}
				}
				spawnWorker()
			}()
		}

		peer, perr := d.resolveDownloadPeer(runCtx, primaryClient.API(), req.Namespace, req.ChatID, req.ChatType)
		if perr != nil {
			return perr
		}

		tracker.Emit("准备下载", "正在获取首批媒体位置并恢复传输…")
		itemByID := make(map[int]takapp.NativeDownloadItem, len(orderedItems))
		msgIDs := make([]int, 0, len(orderedItems))
		for _, it := range orderedItems {
			itemByID[it.MsgID] = it
			msgIDs = append(msgIDs, it.MsgID)
		}

		// Fetch ONLY the first small batch synchronously (~0.3s) so downloads begin
		// immediately instead of waiting for hundreds of messages to be queried.
		firstBatchSize := min(len(msgIDs), max(16, req.Concurrent*4))
		firstMedia, merr := fetchMediaLocations(runCtx, primaryClient.API(), peer, msgIDs[:firstBatchSize], itemByID)
		if merr != nil {
			return merr
		}

		sampleDC := 0
		for _, id := range msgIDs[:firstBatchSize] {
			if mf := firstMedia[id]; mf != nil && mf.DCID > 0 {
				sampleDC = mf.DCID
				break
			}
		}
		log.Printf("native-dl: start slug=%s chat=%d totalItems=%d resumedFiles=%d homeDC=%d sampleDC=%d poolSize=%d concurrent=%d threads=%d setupMs=%d hasProxy=%v",
			req.Slug, req.ChatID, len(msgIDs), len(resumedMap), homeDC, sampleDC, poolSize, req.Concurrent, req.Threads, time.Since(tStart).Milliseconds(), strings.TrimSpace(req.Proxy) != "")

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

		jobs := make(chan *resolvedMediaFile, 64)
		var (
			feedErrMu sync.Mutex
			feedErr   error
		)
		go func() {
			defer close(jobs)
			for _, id := range msgIDs[:firstBatchSize] {
				if mf, ok := firstMedia[id]; ok && mf != nil && mf.Location != nil {
					select {
					case jobs <- mf:
					case <-runCtx.Done():
						return
					}
				}
			}
			const streamBatch = 100
			for start := firstBatchSize; start < len(msgIDs); start += streamBatch {
				if runCtx.Err() != nil {
					return
				}
				end := min(len(msgIDs), start+streamBatch)
				batchIDs := msgIDs[start:end]
				mediaMap, berr := fetchMediaLocations(runCtx, primaryClient.API(), peer, batchIDs, itemByID)
				if berr != nil {
					if runCtx.Err() == nil {
						feedErrMu.Lock()
						if feedErr == nil {
							feedErr = berr
						}
						feedErrMu.Unlock()
					}
					return
				}
				for _, id := range batchIDs {
					if mf, ok := mediaMap[id]; ok && mf != nil && mf.Location != nil {
						select {
						case jobs <- mf:
						case <-runCtx.Done():
							return
						}
					}
				}
			}
		}()

		workers := max(1, min(req.Concurrent, len(msgIDs)))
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
					if ferr := downloadSingleMediaFile(runCtx, primaryClient.API(), connPool, peer, req, cacheDir, mf, itemByID[mf.MsgID], tracker); ferr != nil {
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
		// Flush the last sub-tick completions on every exit path, including
		// partial failure and cancellation. Don't claim unfinished work succeeded.
		feedErrMu.Lock()
		fErr := feedErr
		feedErrMu.Unlock()
		if runCtx.Err() != nil || len(failedIDs) > 0 || fErr != nil {
			tracker.Emit("正在收尾", "正在保留已完成的文件")
		}
		if runCtx.Err() != nil {
			return context.Canceled
		}
		if len(failedIDs) > 0 {
			return &takapp.PartialMediaError{
				Count: len(failedIDs),
				IDs:   strings.Join(failedIDs, ", "),
				Cause: firstErr,
			}
		}
		if fErr != nil {
			return fmt.Errorf("获取后续媒体位置失败：%w", fErr)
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
	var revision uint64
	if d.online != nil {
		revision = d.online.revision(ns)
	}
	cacheKey := fmt.Sprintf("%s:%d:%d:%s", ns, revision, chatID, chatType)
	d.peerMu.Lock()
	if cached, ok := d.peerCache[cacheKey]; ok && cached != nil {
		d.peerMu.Unlock()
		return cached, nil
	}
	d.peerMu.Unlock()

	cachePeer := func(p tg.InputPeerClass) tg.InputPeerClass {
		if p != nil {
			d.peerMu.Lock()
			if d.peerCache == nil {
				d.peerCache = make(map[string]tg.InputPeerClass)
			}
			d.peerCache[cacheKey] = p
			d.peerMu.Unlock()
		}
		return p
	}

	// 1. Fast path: check in-memory and cached online chats for AccessHash.
	if d.online != nil {
		if c, ok := findOnlineChatByID(d.online.Chats(ns), chatID, chatType); ok {
			if p := peerInputFromChat(c); p != nil {
				return cachePeer(p), nil
			}
		}
		if cached := d.online.Cached(ns); cached != nil {
			if c, ok := findOnlineChatByID(cached.Chats, chatID, chatType); ok {
				if p := peerInputFromChat(c); p != nil {
					return cachePeer(p), nil
				}
			}
		}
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
			if dto.ID == chatID && onlineMatchesLocalType(dto, chatType) {
				if p := peerInputFromChat(dto); p != nil {
					return cachePeer(p), nil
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
		return cachePeer(&tg.InputPeerChat{ChatID: chatID}), nil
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
			it, requested := itemByID[msg.ID]
			if !requested {
				continue
			}
			// messages.getMessages takes only message IDs for users and
			// basic groups. An ID from a different account can resolve to an
			// unrelated dialog, even when the requested peer itself is valid.
			if !matchesDownloadPeer(peer, msg.PeerID) {
				return nil, fmt.Errorf("消息 %d 不属于所选聊天，请确认当前 Telegram 账号与档案匹配", msg.ID)
			}
			if mf := extractResolvedMedia(msg, it.FileName, it.Kind); mf != nil {
				out[msg.ID] = mf
			}
		}
	}
	return out, nil
}

func matchesDownloadPeer(want tg.InputPeerClass, got tg.PeerClass) bool {
	switch p := want.(type) {
	case *tg.InputPeerUser:
		u, ok := got.(*tg.PeerUser)
		return ok && u.UserID == p.UserID
	case *tg.InputPeerChat:
		c, ok := got.(*tg.PeerChat)
		return ok && c.ChatID == p.ChatID
	case *tg.InputPeerChannel:
		c, ok := got.(*tg.PeerChannel)
		return ok && c.ChannelID == p.ChannelID
	}
	return false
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
	pool *nativeConnPool,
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
		if next.DocID != mf.DocID || next.IsPhoto != mf.IsPhoto || next.Size != mf.Size {
			return errors.New("消息中的媒体已更换，请重新下载以免混用不同文件的分片")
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

	var zeroByteFloods atomic.Int32
	fetchChunk := func(chunkCtx context.Context, offset int64, limit int) ([]byte, error) {
		maxAttempts := max(6, req.MaxRetries+3)
		chunkTimeout := 20 * time.Second
		if req.StallSec > 0 {
			sec := req.StallSec / 2
			if sec < 15 {
				sec = 15
			}
			if sec > 25 {
				sec = 25
			}
			chunkTimeout = time.Duration(sec) * time.Second
		}

		var lastErr error
		routeRecycles := 0
		var floodWaited time.Duration
		const maxFloodWaitTotal = 3 * time.Minute
		const maxZeroByteFloods = 6
		for attempt := 0; attempt < maxAttempts; attempt++ {
			if chunkCtx.Err() != nil {
				return nil, chunkCtx.Err()
			}
			loc, dc := getLocDC()
			if werr := pool.WaitFloodCooldown(chunkCtx, dc); werr != nil {
				return nil, werr
			}
			epochCtx := pool.EpochContext()
			lease, aerr := pool.Acquire(chunkCtx, dc)
			if aerr != nil {
				lastErr = aerr
				log.Printf("native-dl: msg=%d dc=%d offset=%d attempt=%d pool.Acquire err: %v", mf.MsgID, dc, offset, attempt+1, aerr)
				tracker.SetDetail(fmt.Sprintf("DC %d 连接重试（%d/%d）：%v", dc, attempt+1, maxAttempts, aerr))
				select {
				case <-time.After(time.Duration(min(4, attempt+1)) * time.Second):
					continue
				case <-chunkCtx.Done():
					return nil, chunkCtx.Err()
				}
			}

			reqCtx, cancel := context.WithTimeout(chunkCtx, chunkTimeout)
			stopEpochWatch := context.AfterFunc(epochCtx, cancel)
			res, uerr := lease.api.UploadGetFile(reqCtx, &tg.UploadGetFileRequest{
				Precise:      true,
				CDNSupported: false,
				Location:     loc,
				Offset:       offset,
				Limit:        limit,
			})
			stopEpochWatch()
			cancel()

			if uerr == nil {
				pool.RecordFloodSuccess(dc)
				lease.ReportSuccess()
				lease.Release()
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
			// If a proxy node switch recycled the pool, aborting this in-flight
			// RPC is expected: do not burn retry budget; re-acquire on the new node.
			if epochCtx.Err() != nil && chunkCtx.Err() == nil && routeRecycles < 8 {
				lease.Release()
				routeRecycles++
				attempt--
				tracker.SetDetail("代理节点已切换，正在自动重建连接并恢复下载…")
				tracker.Emit("重连网络中", "代理节点已切换，正在自动重建连接并恢复下载…")
				select {
				case <-time.After(250 * time.Millisecond):
					continue
				case <-chunkCtx.Done():
					return nil, chunkCtx.Err()
				}
			}
			errText := uerr.Error()
			isTimeoutLike := errors.Is(uerr, context.DeadlineExceeded) ||
				strings.Contains(errText, "retryUntilAck") ||
				strings.Contains(errText, "waitSession") ||
				strings.Contains(errText, "engine forcibly closed") ||
				strings.Contains(errText, "connection reset") ||
				strings.Contains(errText, "connection refused") ||
				strings.Contains(errText, "EOF")
			if isTimeoutLike {
				lease.ReportTimeout()
			}
			lease.Release()
			log.Printf("native-dl: msg=%d dc=%d slot=%d offset=%d attempt=%d/%d upload.getFile err: %v",
				mf.MsgID, dc, lease.slotID, offset, attempt+1, maxAttempts, uerr)

			if chunkCtx.Err() != nil {
				return nil, chunkCtx.Err()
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
			if d, ok := tgerr.AsFloodWait(uerr); ok {
				if d > 90*time.Second {
					return nil, friendlyOnlineError(uerr)
				}
				if pf.DoneBytes() == 0 && d <= 15*time.Second {
					if n := zeroByteFloods.Add(1); n >= maxZeroByteFloods {
						return nil, fmt.Errorf("单文件持续返回限流（0 字节，msg=%d · 可能已失效或受限）: %w", mf.MsgID, uerr)
					}
				}
				pool.RecordFloodWait(dc, d)
				waitStart := time.Now()
				tracker.SetDetail(fmt.Sprintf("Telegram 限流等待后重试（msg %d · DC %d · %ds）", mf.MsgID, dc, max(1, int(d.Seconds()))))
				if werr := pool.WaitFloodCooldown(chunkCtx, dc); werr != nil {
					return nil, werr
				}
				floodWaited += max(d, time.Since(waitStart))
				if floodWaited <= maxFloodWaitTotal {
					attempt--
				}
				continue
			}

			tracker.SetDetail(fmt.Sprintf("分块重试中（msg %d · DC %d · %d/%d）：%v", mf.MsgID, dc, attempt+1, maxAttempts, uerr))
			backoff := time.Duration(min(5, 1<<uint(min(attempt, 2)))) * time.Second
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
		// Keep active snapshot intact on user pause/cancel so the UI displays the
		// exact paused files with yellow paused progress bars.
		tracker.AbortFile(mf.MsgID, doneNow, ctx.Err() != nil)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Printf("native-dl: msg=%d (%s) failed after %d bytes: %v", mf.MsgID, displayName, doneNow, dlErr)
		return dlErr
	}

	tracker.SetFileStage(mf.MsgID, "正在写入档案库")
	if _, err := pf.CommitToMediaDir(ctx, req.MediaDir, finalName); err != nil {
		_ = pf.ClosePreserve()
		tracker.AbortFile(mf.MsgID, pf.DoneBytes(), ctx.Err() != nil)
		return err
	}
	tracker.FinishFile(mf.MsgID, pf.DoneBytes())
	return nil
}
