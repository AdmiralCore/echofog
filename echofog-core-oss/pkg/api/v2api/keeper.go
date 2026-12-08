package v2api

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand"
	"net"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/retry"
)

// LinkState is what the status line says about the connection. It has exactly four values:
// there is no route, there is nothing to dial, the node is looking for a route, or it holds N live
// sessions.
type LinkState string

const (
	LinkOffline    LinkState = "offline"
	LinkConnecting LinkState = "connecting"
	LinkConnected  LinkState = "connected"
	// LinkNoEntry: no entry node and no known card, so no dial can be made until the user adds
	// an entry or opens a link.
	LinkNoEntry LinkState = "no-entry"
)

// LinkStatus is the connection state and the failure class behind it. It never carries an
// address, a card or a list line.
type LinkStatus struct {
	State    LinkState `json:"state"`
	Reason   string    `json:"reason"`
	Sessions int       `json:"sessions"`
}

// Failure classes of the keeper that are not dial errors.
const (
	// ReasonNetwork means the interfaces have no uplink at all; nothing is dialed until one
	// appears, so an outage spends no traffic.
	ReasonNetwork = "network"
	// ReasonBackground means the app is suspended in the background.
	ReasonBackground = "background"
)

// Limits of one keeper run.
const (
	v2KeeperInterval   = 5 * time.Second
	v2KeeperTimeout    = 45 * time.Second
	v2KeeperOffline    = 30 * time.Second
	v2KeeperMinBackoff = time.Second
	v2KeeperMaxBackoff = 60 * time.Second
	v2KeeperCandidates = 3
	v2KeeperCardDial   = 8 * time.Second
	// v2KeeperAttemptsLimit is the traffic budget of one minute: the keeper starts no more than
	// two dial runs in it, whether the route is missing or the dials do not answer. A returned
	// uplink is never held back by it.
	v2KeeperAttemptsLimit = 2
	// v2KeeperRetrySlack is how long after the pause of a listed entry ends the keeper dials it again.
	v2KeeperRetrySlack = 200 * time.Millisecond
	// v2KeeperRetryFloor is the least pause before such a run: the pauses of several dead entries end
	// one after another, and each end must not make a run of its own.
	v2KeeperRetryFloor = 5 * time.Second
	// v2KeeperMigrate bounds one Runtime.NetworkChanged call.
	v2KeeperMigrate = 5 * time.Second
)

// NetProbe is the platform part of the network watcher: a snapshot of the interfaces and
// whether any of them is an uplink. The fingerprint is compared with the previous one; nothing
// about it reaches the log.
type NetProbe interface {
	Snapshot() (fingerprint string, up bool)
}

// Interfaces is the production probe: an ordinary poll of net.Interfaces every keeper tick.
// It is deliberately not an OS event subscription, so Windows and Linux behave the same and the
// watcher stays testable with fake snapshots (decision of 2026-11-12).
type Interfaces struct {
	// dial is the route probe: a UDP connect finds the provider without sending a packet.
	dial func(network, address string) (net.Conn, error)
	// list returns the interfaces with their addresses; nil reads the operating system.
	list func() ([]v2Iface, error)
}

// v2Iface is one interface as the probe sees it: the fields that decide the provider and the
// fingerprint. The virtual adapters of a VPN or WSL are only visible here, never chosen by address.
type v2Iface struct {
	Index int
	Name  string
	MTU   int
	Flags net.Flags
	Addrs []net.IP
}

// v2RouteProbeAddr is the destination of the route probe. A UDP connect only asks the routing
// table for a source address; no packet is sent, so an outage spends no traffic.
const v2RouteProbeAddr = "1.1.1.1:53"

func (v Interfaces) Snapshot() (string, bool) {
	provider, ok := v.provider()
	if !ok {
		return "no-route", false
	}
	ifs, err := v.interfaces()
	if err != nil {
		return "route|" + provider.String(), true
	}
	for _, in := range ifs {
		if in.Flags&net.FlagUp == 0 || in.Flags&net.FlagLoopback != 0 {
			continue
		}
		for _, a := range in.Addrs {
			if a.Equal(provider) {
				if v2VirtualIface(in.Name) {
					// A VPN tunnel, WSL/Hyper-V vEthernet or Teredo owns the only default route:
					// there is no way out, and traffic through it is not connectivity.
					return "virtual|" + v2IfaceFingerprint(in), false
				}
				return v2IfaceFingerprint(in), true
			}
		}
	}
	// The route exists but the owning interface is not listed (a platform detail): the provider
	// address still changes when the uplink changes.
	return "route|" + provider.String(), true
}

// v2VirtualIface names the virtual adapters that may carry a default route of their own: a VPN
// tunnel (Radmin, TAP), a WSL or Hyper-V vEthernet, Teredo. The operating system prefers a physical
// adapter by route metric, so a virtual provider means no physical route is left; such an adapter
// is never an uplink.
func v2VirtualIface(name string) bool {
	n := strings.ToLower(name)
	for _, marker := range []string{"radmin", "tap-", "tap ", "vethernet", "wsl", "teredo", "hyper-v"} {
		if strings.Contains(n, marker) {
			return true
		}
	}
	return false
}

// provider returns the local address the default route sends from. A UDP connect never leaves the
// host and fails with "network is unreachable" when there is no route: exactly the uplink signal.
func (v Interfaces) provider() (net.IP, bool) {
	dial := v.dial
	if dial == nil {
		dial = net.Dial
	}
	conn, err := dial("udp", v2RouteProbeAddr)
	if err != nil {
		return nil, false
	}
	defer conn.Close()
	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || addr.IP == nil || addr.IP.IsUnspecified() {
		return nil, false
	}
	return addr.IP, true
}

// interfaces reads the operating system interfaces when no list is injected.
func (v Interfaces) interfaces() ([]v2Iface, error) {
	if v.list != nil {
		return v.list()
	}
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	out := make([]v2Iface, 0, len(ifs))
	for _, in := range ifs {
		addrs, _ := in.Addrs()
		ips := make([]net.IP, 0, len(addrs))
		for _, a := range addrs {
			if ip, _, err := net.ParseCIDR(a.String()); err == nil {
				ips = append(ips, ip)
			}
		}
		out = append(out, v2Iface{Index: in.Index, Name: in.Name, MTU: in.MTU, Flags: in.Flags, Addrs: ips})
	}
	return out, nil
}

// v2IfaceFingerprint names one interface and its addresses. Addresses are sorted, so the order the
// operating system returns them in is not a network change.
func v2IfaceFingerprint(in v2Iface) string {
	addrs := make([]string, 0, len(in.Addrs))
	for _, a := range in.Addrs {
		addrs = append(addrs, a.String())
	}
	sort.Strings(addrs)
	var b strings.Builder
	fmt.Fprintf(&b, "%d|%s|%d|%d|", in.Index, in.Name, in.MTU, in.Flags)
	for _, a := range addrs {
		b.WriteString(a)
		b.WriteString(",")
	}
	return b.String()
}

// KeeperConfig is the wiring of the connection keeper. Every clock, probe and dial is injected,
// so a test drives it with fake snapshots and no network.
type KeeperConfig struct {
	// returnSpread draws the moment of the dial after the network or the entry node came back, so
	// that the clients of one entry node do not all dial it at once; nil: at once. returned is told
	// of a return of the network.
	returnSpread func(time.Duration) time.Duration
	returned     func(now time.Time)
	log          *slog.Logger
	now          func() time.Time
	probe        NetProbe
	sessions     func() int
	background   func() v2node.Background
	dialCards    func(context.Context) (joined int, class string)
	dialEntries  func(context.Context) (joined int, class string)
	// dialRemembered dials the nodes reached before, when no entry answers; remember notes the trusted
	// nodes that have a session now.
	dialRemembered  func(context.Context) (joined int)
	remember        func(context.Context)
	networkChanged  func(context.Context) error
	interval        time.Duration
	timeout         time.Duration
	offlineInterval time.Duration
	minBackoff      time.Duration
	maxBackoff      time.Duration
	// migrate bounds Runtime.NetworkChanged: a carrier dial that hangs must not keep Stop waiting.
	migrate time.Duration
	jitter  func(time.Duration) time.Duration
	// syncDial runs the dial on the caller's goroutine; production keeps it false so the network
	// watcher is never blocked by a dial.
	syncDial bool
	// hasRoute says whether there is anything to dial: an entry or a known card. Nil: there is.
	hasRoute func() bool
	// onChange is told each change of the state or its class, in the order the journal gets it.
	onChange func(LinkStatus)
	// beginRun starts a dial run for one pass (v2node.Runtime.BeginDialRun): the pauses of a
	// carrier pair wait until every candidate of the pass had its turn. Nil: no runs.
	beginRun func(context.Context) (context.Context, func())
	// entryRetry is how long until a listed entry may be tried again while the node never had a
	// session (v2node.Runtime.FirstEntryRetry). The keeper dials then, outside its pause and budget.
	entryRetry func() (time.Duration, bool)
	// retryEntries dials again an entry of the user that has no session while the node has others: its
	// own pauses, outside the budget of the runs. It is called on a step with a session and a network.
	// Nil: none.
	retryEntries func(ctx context.Context, now time.Time)
	// entrySession is the rule of a phone (E19-2, Р4): the keeper wants a session with the entry node,
	// not any session. It says whether an entry node is named and whether a session with it lives, and
	// gives the channel of that session's end. Nil: any session will do, as on the desktop.
	entrySession func() (end <-chan struct{}, live, named bool)
	// stable is how long a session with the entry node must have lasted for the keeper to dial again at
	// once when it ends; a shorter one waits for the pause (a node that drops every session is not
	// dialed without end). Zero: 10 seconds.
	stable time.Duration
	// watching is told when the keeper begins to wait for the end of a session (tests).
	watching func()
}

// stableFor is how long a session with the entry node must have lasted to be dialed again at once.
func (c KeeperConfig) stableFor() time.Duration {
	if c.stable > 0 {
		return c.stable
	}
	return 10 * time.Second
}

func (c KeeperConfig) anyRoute() bool { return c.hasRoute == nil || c.hasRoute() }

func (c KeeperConfig) tick() time.Duration {
	if c.interval > 0 {
		return c.interval
	}
	return v2KeeperInterval
}

func (c KeeperConfig) dialTimeout() time.Duration {
	if c.timeout > 0 {
		return c.timeout
	}
	return v2KeeperTimeout
}

func (c KeeperConfig) offline() time.Duration {
	if c.offlineInterval > 0 {
		return c.offlineInterval
	}
	return v2KeeperOffline
}

func (c KeeperConfig) migrateTimeout() time.Duration {
	if c.migrate > 0 {
		return c.migrate
	}
	return v2KeeperMigrate
}

func (c KeeperConfig) grow(d time.Duration) time.Duration {
	min := c.minBackoff
	if min <= 0 {
		min = v2KeeperMinBackoff
	}
	max := c.maxBackoff
	if max <= 0 {
		max = v2KeeperMaxBackoff
	}
	if d <= 0 {
		return min
	}
	d *= 2
	if d > max {
		return max
	}
	return d
}

func (c KeeperConfig) spread(d time.Duration) time.Duration {
	if c.jitter != nil {
		return c.jitter(d)
	}
	return jitter(d)
}

func (c KeeperConfig) nowTime() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c KeeperConfig) liveSessions() int {
	if c.sessions != nil {
		return c.sessions()
	}
	return 0
}

func (c KeeperConfig) appBackground() v2node.Background {
	if c.background != nil {
		return c.background()
	}
	return v2node.BackgroundForeground
}

// jitter spreads a delay by ±20 % (AD13): many nodes that lost the same bootstrap must not retry
// in lockstep. A nil duration stays nil.
func jitter(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	span := int64(d / 5)
	if span <= 0 {
		return d
	}
	return d + time.Duration(rand.Int63n(2*span+1)-span)
}

// Keeper keeps the runtime connected: while no live sessions remain it redials the cards of
// the peer store and then the bootstrap entries, with exponential backoff and jitter. A change of
// the interface snapshot migrates live sessions through Runtime.NetworkChanged and retries at
// once. Nothing here logs an address.
type Keeper struct {
	cfg KeeperConfig

	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	seen    bool
	lastFP  string
	up      bool
	state   LinkStatus
	backoff time.Duration
	next    time.Time
	running bool
	// retrying is set while a retryEntries call is in flight: one at a time.
	retrying bool
	logged   string
	// attempts are the start times of the dial runs, pruned to the last minute.
	attempts []time.Time
	// work counts the goroutines the keeper starts: the watcher, the dial runs and the
	// migrations. Stop waits for all of them, bounded by the migrate timeout.
	work atomic.Int32

	// wake asks the watcher to look now; forced makes the next step dial through the pause.
	wake    chan struct{}
	forced  bool
	netBack bool // the platform reported a change of the network (NetworkChanged)
	// retry is set when next is the end of the pause of a listed entry (entryRetry).
	retry bool
	// The session with the entry node the keeper waits for (entrySession): its end channel, when the
	// keeper first saw it, and whether it saw one.
	entryEnd   <-chan struct{}
	entrySince time.Time
	sawEntry   bool
}

func NewKeeper(cfg KeeperConfig) *Keeper { return &Keeper{cfg: cfg, wake: make(chan struct{}, 1)} }

// start begins the watcher. It is idempotent: a second call during a run does nothing.
func (k *Keeper) Start(ctx context.Context) {
	if k == nil || k.cfg.probe == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	k.mu.Lock()
	if k.cancel != nil {
		k.mu.Unlock()
		return
	}
	k.ctx, k.cancel = context.WithCancel(ctx)
	runctx := k.ctx
	k.mu.Unlock()
	k.run(func() {
		var spent <-chan struct{} // an end channel the keeper has looked at already
		k.step(runctx, k.cfg.nowTime())
		for {
			wait := k.cfg.tick()
			if d, ok := k.untilNext(k.cfg.nowTime()); ok && d < wait {
				wait = d
			}
			t := time.NewTimer(wait)
			end := k.watched()
			if end == spent {
				end = nil
			}
			select {
			case <-runctx.Done():
				t.Stop()
				return
			case <-end:
				spent = end
			case <-k.wake:
			case <-t.C:
			}
			t.Stop()
			k.step(runctx, k.cfg.nowTime())
		}
	})
}

// watched is the end channel of the session with the entry node the keeper waits for, or nil.
func (k *Keeper) watched() <-chan struct{} {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.entryEnd
}

// untilNext is the time left of a pause the keeper waits out before it dials: the watcher must not
// wait for its tick then.
func (k *Keeper) untilNext(now time.Time) (time.Duration, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.state.State != LinkConnecting || k.running || k.next.IsZero() || !k.next.After(now) {
		return 0, false
	}
	return max(k.next.Sub(now), 10*time.Millisecond), true
}

// run starts one goroutine of the keeper and counts it both in wg and in work: Stop can then wait
// for every goroutine, not only the watcher, with a bound of its own.
func (k *Keeper) run(fn func()) {
	k.work.Add(1)
	k.wg.Add(1)
	go func() {
		defer k.wg.Done()
		defer k.work.Add(-1)
		fn()
	}()
}

// stop ends the watcher and waits for the work of the keeper: the dial in flight and a migration
// that outlived its timeout. The wait is bounded by the migrate timeout, so a carrier dial that
// ignores the context cannot keep Stop forever; such a goroutine stays tracked in wg.
func (k *Keeper) Stop() {
	if k == nil {
		return
	}
	k.mu.Lock()
	cancel := k.cancel
	k.cancel = nil
	k.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if !k.waitWork(k.cfg.migrateTimeout()) && k.cfg.log != nil {
		k.cfg.log.Debug("v2 link: a keeper goroutine outlived Stop; it is bounded by its own timeout")
	}
}

// waitWork polls the goroutine counter until it reaches zero or d passes.
func (k *Keeper) waitWork(d time.Duration) bool {
	if k.work.Load() == 0 {
		return true
	}
	deadline := time.Now().Add(d)
	t := time.NewTicker(2 * time.Millisecond)
	defer t.Stop()
	for {
		if k.work.Load() == 0 {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		<-t.C
	}
}

// step observes the interfaces and the live sessions once. It never dials while there is no
// uplink or while the app is suspended, keeps at most one run in flight, and retries at once after
// a network change or when an uplink comes back.
func (k *Keeper) step(ctx context.Context, now time.Time) {
	if k == nil || k.cfg.probe == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	fp, up := k.cfg.probe.Snapshot()

	if k.cfg.remember != nil && k.cfg.liveSessions() > 0 {
		k.cfg.remember(ctx)
	}
	k.mu.Lock()
	changed := k.seen && fp != k.lastFP
	cameOnline := k.seen && up && !k.up
	k.mu.Unlock()

	// A new uplink says nothing about the old paths: migrate the live sessions before the keeper
	// decides whether it has to dial. A migration is bounded: a carrier dial that hangs must not
	// keep the watcher or Stop waiting.
	if changed && up && k.cfg.networkChanged != nil {
		k.migrate(ctx)
	}

	// Asked outside the lock: it reads the entry list and the card stores.
	route := k.cfg.liveSessions() > 0 || k.cfg.anyRoute()
	var entryEnd <-chan struct{}
	var entryLive, entryNamed bool
	if k.cfg.entrySession != nil {
		entryEnd, entryLive, entryNamed = k.cfg.entrySession()
	}

	k.mu.Lock()
	k.seen, k.lastFP, k.up = true, fp, up
	sessions := k.cfg.liveSessions()
	background := k.cfg.appBackground()
	forced := k.forced
	k.forced = false
	returned := changed || cameOnline || k.netBack
	k.netBack = false

	// A phone wants a session with its entry node, not any session (E19-2, Р4).
	have := sessions > 0
	watch := false
	if k.cfg.entrySession != nil && entryNamed {
		have = entryLive
		switch {
		case entryLive:
			if k.entryEnd != entryEnd {
				k.entryEnd, k.entrySince, watch = entryEnd, now, true
			}
			k.sawEntry = true
		case k.sawEntry:
			// The session ended. One that did not last waits for the pause, so that a node that drops
			// every session is not dialed without end; one that lasted is dialed again at once.
			k.sawEntry, k.entryEnd = false, nil
			if now.Sub(k.entrySince) < k.cfg.stableFor() {
				k.backoff = k.cfg.grow(k.backoff)
				k.next = now.Add(k.cfg.spread(k.backoff))
			} else {
				k.backoff, k.next = 0, time.Time{}
				if k.cfg.returnSpread != nil { // the entry node may have ended every session at once
					k.next, k.retry = now.Add(k.cfg.returnSpread(retry.ReturnSpread)), true
				}
			}
		}
	}

	dial := false
	switch {
	case have:
		k.state = LinkStatus{State: LinkConnected, Sessions: sessions}
		k.backoff, k.next = 0, time.Time{}
	case background == v2node.BackgroundSuspended:
		k.state = LinkStatus{State: LinkOffline, Reason: ReasonBackground}
		k.next = now.Add(k.cfg.offline())
	case !up:
		k.state = LinkStatus{State: LinkOffline, Reason: ReasonNetwork}
		k.next = now.Add(k.cfg.offline())
	case !route:
		k.state = LinkStatus{State: LinkNoEntry}
		k.backoff, k.next = 0, time.Time{} // the first entry or card is dialed at once
	default:
		reason := ""
		if k.state.State == LinkConnecting {
			reason = k.state.Reason
		}
		spread := returned && up && k.cfg.returnSpread != nil
		if changed || cameOnline || forced {
			reason = ""
			k.backoff, k.next = 0, now
		}
		if spread {
			// the dial after a return waits a moment of its own, and goes then whatever the budget
			k.next, k.retry = now.Add(k.cfg.returnSpread(retry.ReturnSpread)), true
		}
		k.state = LinkStatus{State: LinkConnecting, Reason: reason}
		// A returned uplink and a wake ignore the budget: the dial after them must happen at once.
		budget := changed || cameOnline || forced || k.retry || k.attemptBudgetLocked(now)
		if budget && !k.running && !now.Before(k.next) {
			dial = true
			k.running, k.retry = true, false
		}
	}
	k.mu.Unlock()

	k.logState()
	if returned && up && k.cfg.returned != nil {
		k.cfg.returned(now)
	}
	if watch && k.cfg.watching != nil {
		k.cfg.watching()
	}
	if dial {
		k.beginDial(ctx)
		return
	}
	if have && up && background != v2node.BackgroundSuspended && k.cfg.retryEntries != nil {
		k.retryListed(ctx, now)
	}
}

// retryListed lets the entries of the user that have no session be dialed again, one call at a time:
// an entry that failed once is not forgotten while another node keeps the keeper content.
func (k *Keeper) retryListed(ctx context.Context, now time.Time) {
	k.mu.Lock()
	if k.retrying {
		k.mu.Unlock()
		return
	}
	k.retrying = true
	k.mu.Unlock()
	call := func() {
		defer func() {
			k.mu.Lock()
			k.retrying = false
			k.mu.Unlock()
		}()
		k.cfg.retryEntries(ctx, now)
	}
	if k.cfg.syncDial {
		call()
		return
	}
	k.run(call)
}

func (k *Keeper) beginDial(ctx context.Context) {
	k.noteAttempt()
	if k.cfg.syncDial {
		k.dial(ctx)
		return
	}
	k.run(func() { k.dial(ctx) })
}

// migrate runs one NetworkChanged under the migrate timeout. The call is made on its own goroutine
// and abandoned after the deadline, so a carrier dial that ignores the context cannot delay Stop;
// the runtime's NetworkChanged returns on the context as a rule, the timeout is the safety net.
func (k *Keeper) migrate(ctx context.Context) error {
	mctx, cancel := context.WithTimeout(ctx, k.cfg.migrateTimeout())
	defer cancel()
	done := make(chan error, 1)
	k.run(func() { done <- k.cfg.networkChanged(mctx) })
	select {
	case err := <-done:
		if err != nil && k.cfg.log != nil {
			k.cfg.log.Debug("v2 link: the network change left a path unmoved", "class", v2node.DialFailureClass(err))
		}
		return err
	case <-mctx.Done():
		if k.cfg.log != nil {
			k.cfg.log.Debug("v2 link: the network change did not finish", "class", v2node.FailTimeout)
		}
		return mctx.Err()
	}
}

// noteAttempt records the start of a dial run and drops the attempts older than a minute: the
// offline budget of the feedback is then visible to tests and to an operator.
func (k *Keeper) noteAttempt() {
	now := k.cfg.nowTime()
	cutoff := now.Add(-time.Minute)
	k.mu.Lock()
	kept := k.attempts[:0]
	for _, at := range k.attempts {
		if !at.Before(cutoff) {
			kept = append(kept, at)
		}
	}
	k.attempts = append(kept, now)
	k.mu.Unlock()
}

// attemptBudgetLocked prunes the attempts older than a minute and reports whether one more dial
// run fits in the budget. The caller holds k.mu. A returned uplink never comes here: it dials at
// once (step checks changed and cameOnline first).
func (k *Keeper) attemptBudgetLocked(now time.Time) bool {
	cutoff := now.Add(-time.Minute)
	kept := k.attempts[:0]
	for _, at := range k.attempts {
		if !at.Before(cutoff) {
			kept = append(kept, at)
		}
	}
	k.attempts = kept
	return len(kept) < v2KeeperAttemptsLimit
}

// dialNow runs one dial at once unless another run is in flight: the entry added by the user is
// dialed by the same keeper, never by a second bootstrap run beside it.
func (k *Keeper) DialNow(ctx context.Context) {
	if k == nil || k.cfg.probe == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	k.mu.Lock()
	if k.running {
		k.mu.Unlock()
		return
	}
	k.running = true
	k.mu.Unlock()
	k.beginDial(ctx)
}

// dial runs one attempt: the cards/DHT candidates first, the bootstrap entries second. It never
// runs twice at a time: the running flag is set by step before this call.
// rememberedAfter is how long silent entry nodes are waited for before the remembered ones are asked too.
const rememberedAfter = 3 * time.Second

func (k *Keeper) dial(ctx context.Context) {
	dctx, cancel := context.WithTimeout(ctx, k.cfg.dialTimeout())
	defer cancel()

	end := func() {}
	if k.cfg.beginRun != nil {
		dctx, end = k.cfg.beginRun(dctx)
	}

	joined, class := 0, ""
	if k.cfg.dialCards != nil && k.cfg.entrySession == nil {
		joined, class = k.cfg.dialCards(dctx)
	}
	// The remembered nodes are asked when the entries have brought nothing, or have said nothing for
	// rememberedAfter: a silent address would otherwise take the whole term of the dial.
	fromMemory := 0
	var asking sync.WaitGroup
	failed, answered := make(chan struct{}), make(chan struct{})
	if joined == 0 && k.cfg.dialRemembered != nil {
		asking.Add(1)
		go func() {
			defer asking.Done()
			wait := time.NewTimer(rememberedAfter)
			defer wait.Stop()
			select {
			case <-answered:
				return
			case <-failed:
			case <-wait.C:
			}
			fromMemory = k.cfg.dialRemembered(dctx)
		}()
	}
	if joined == 0 && k.cfg.dialEntries != nil {
		n, c := k.cfg.dialEntries(dctx)
		if n > 0 {
			joined = n
		}
		if c != "" {
			class = c
		}
	}
	if joined > 0 {
		close(answered)
	} else {
		close(failed)
	}
	asking.Wait()
	if joined == 0 && fromMemory > 0 {
		joined, class = fromMemory, ""
	}

	end() // the pauses the run owes start before the next pass can

	now := k.cfg.nowTime()
	route := joined > 0 || k.cfg.anyRoute()
	var wait time.Duration
	retry := false
	if joined == 0 && k.cfg.entryRetry != nil {
		wait, retry = k.cfg.entryRetry()
	}
	k.mu.Lock()
	k.running, k.retry = false, false
	switch {
	case joined > 0:
		k.backoff, k.next = 0, time.Time{}
		k.state = LinkStatus{State: LinkConnected, Sessions: joined}
	case !k.up:
		k.backoff = k.cfg.grow(k.backoff)
		k.next = now.Add(k.cfg.offline())
		k.state = LinkStatus{State: LinkOffline, Reason: ReasonNetwork}
	case !route:
		k.backoff, k.next = 0, time.Time{}
		k.state = LinkStatus{State: LinkNoEntry}
	default:
		if retry {
			k.retry, k.next = true, now.Add(max(wait+v2KeeperRetrySlack, v2KeeperRetryFloor))
		} else {
			k.backoff = k.cfg.grow(k.backoff)
			k.next = now.Add(k.cfg.spread(k.backoff))
		}
		k.state = LinkStatus{State: LinkConnecting, Reason: class}
	}
	k.mu.Unlock()
	k.logState()
}

// status is the current connection state; the session count is read live so a dropped last
// session never shows as connected for longer than one tick.
func (k *Keeper) Status() LinkStatus {
	if k == nil {
		return LinkStatus{}
	}
	k.mu.Lock()
	st := k.state
	k.mu.Unlock()
	st.Sessions = k.cfg.liveSessions()
	if st.State == LinkConnected && st.Sessions == 0 {
		st.State = LinkConnecting
	}
	return st
}

// logState reports one change: it tells onChange and writes one line. Both name the state, the
// failure class and the number of sessions — never an address, a card or a list line.
func (k *Keeper) logState() {
	k.mu.Lock()
	st := k.state
	key := string(st.State) + "/" + st.Reason
	if k.logged == key {
		k.mu.Unlock()
		return
	}
	k.logged = key
	k.mu.Unlock()

	if k.cfg.onChange != nil {
		k.cfg.onChange(st)
	}
	if k.cfg.log == nil {
		return
	}

	attrs := []any{"state", string(st.State)}
	if st.Reason != "" {
		attrs = append(attrs, "class", st.Reason)
	}
	if st.State == LinkConnected {
		attrs = append(attrs, "sessions", st.Sessions)
	}
	k.cfg.log.Info("v2 link: "+string(st.State), attrs...)
}

// Attempts is the number of dial runs the keeper started in the last minute.
func (k *Keeper) Attempts() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.attempts)
}

// DialsInRuns says whether the keeper dials in runs of the runtime (BeginDialRun).
func (k *Keeper) DialsInRuns() bool { return k.cfg.beginRun != nil }

// Wake makes the keeper look now: the pause and the budget do not hold it back once. A phone calls
// it when something changed that the keeper cannot see: an entry was added, the app came back.
func (k *Keeper) Wake() {
	if k == nil {
		return
	}
	k.mu.Lock()
	k.forced = true
	k.mu.Unlock()
	select {
	case k.wake <- struct{}{}:
	default:
	}
}

// NetworkChanged moves the live sessions to the network that is there now, as the platform reported
// it, and wakes the keeper: a probe of the interfaces would do the first without the second.
func (k *Keeper) NetworkChanged(ctx context.Context) error {
	if k == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var err error
	if k.cfg.networkChanged != nil {
		err = k.migrate(ctx)
	}
	k.mu.Lock()
	k.netBack = true
	k.mu.Unlock()
	k.Wake()
	return err
}

// DialAndWait dials once, now, and returns when the dial is over: for a fetch the system schedules
// while the app keeps no connection, which needs the way in before it can look at the mailbox. A run
// that is out already is waited for, not skipped, and nobody dials beside it; a session that lives
// leaves nothing to do. The pause does not hold the call back: it asks for the way in now.
func (k *Keeper) DialAndWait(ctx context.Context) {
	if k == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	k.mu.Lock()
	if k.running {
		k.mu.Unlock()
		for k.isRunning() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
		return
	}
	k.mu.Unlock()
	if k.haveSession() {
		return
	}
	k.mu.Lock()
	if k.running { // another caller got in between
		k.mu.Unlock()
		k.DialAndWait(ctx)
		return
	}
	k.running = true
	k.mu.Unlock()
	k.noteAttempt()
	k.dial(ctx)
}

func (k *Keeper) isRunning() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.running
}

// haveSession says whether the keeper has what it wants: a session with the entry node when one is
// named (a phone), else any session.
func (k *Keeper) haveSession() bool {
	if k.cfg.entrySession != nil {
		if _, live, named := k.cfg.entrySession(); named {
			return live
		}
	}
	return k.cfg.liveSessions() > 0
}
