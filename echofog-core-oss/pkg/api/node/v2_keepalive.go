package node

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

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/mux"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/pkg/events"
)

// v2LinkState is what the status line says about the connection. It has exactly four values:
// there is no route, there is nothing to dial, the node is looking for a route, or it holds N live
// sessions.
type v2LinkState string

const (
	v2LinkOffline    v2LinkState = "offline"
	v2LinkConnecting v2LinkState = "connecting"
	v2LinkConnected  v2LinkState = "connected"
	// v2LinkNoEntry: no entry node and no known card, so no dial can be made until the user adds
	// an entry or opens a link.
	v2LinkNoEntry v2LinkState = "no-entry"
)

// v2LinkStatus is the connection state and the failure class behind it. It never carries an
// address, a card or a list line.
type v2LinkStatus struct {
	State    v2LinkState `json:"state"`
	Reason   string      `json:"reason"`
	Sessions int         `json:"sessions"`
}

// Failure classes of the keeper that are not dial errors.
const (
	// v2ReasonNetwork means the interfaces have no uplink at all; nothing is dialed until one
	// appears, so an outage spends no traffic.
	v2ReasonNetwork = "network"
	// v2ReasonBackground means the app is suspended in the background.
	v2ReasonBackground = "background"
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
	// v2KeeperMigrate bounds one Runtime.NetworkChanged call.
	v2KeeperMigrate = 5 * time.Second
)

// v2NetProbe is the platform part of the network watcher: a snapshot of the interfaces and
// whether any of them is an uplink. The fingerprint is compared with the previous one; nothing
// about it reaches the log.
type v2NetProbe interface {
	Snapshot() (fingerprint string, up bool)
}

// v2Interfaces is the production probe: an ordinary poll of net.Interfaces every keeper tick.
// It is deliberately not an OS event subscription, so Windows and Linux behave the same and the
// watcher stays testable with fake snapshots (decision of 2026-11-12).
type v2Interfaces struct {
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

func (v v2Interfaces) Snapshot() (string, bool) {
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
func (v v2Interfaces) provider() (net.IP, bool) {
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
func (v v2Interfaces) interfaces() ([]v2Iface, error) {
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

// v2KeeperConfig is the wiring of the connection keeper. Every clock, probe and dial is injected,
// so a test drives it with fake snapshots and no network.
type v2KeeperConfig struct {
	log             *slog.Logger
	now             func() time.Time
	probe           v2NetProbe
	sessions        func() int
	background      func() v2node.Background
	dialCards       func(context.Context) (joined int, class string)
	dialEntries     func(context.Context) (joined int, class string)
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
	onChange func(v2LinkStatus)
	// beginRun starts a dial run for one pass (v2node.Runtime.BeginDialRun): the pauses of a
	// carrier pair wait until every candidate of the pass had its turn. Nil: no runs.
	beginRun func(context.Context) (context.Context, func())
}

func (c v2KeeperConfig) anyRoute() bool { return c.hasRoute == nil || c.hasRoute() }

func (c v2KeeperConfig) tick() time.Duration {
	if c.interval > 0 {
		return c.interval
	}
	return v2KeeperInterval
}

func (c v2KeeperConfig) dialTimeout() time.Duration {
	if c.timeout > 0 {
		return c.timeout
	}
	return v2KeeperTimeout
}

func (c v2KeeperConfig) offline() time.Duration {
	if c.offlineInterval > 0 {
		return c.offlineInterval
	}
	return v2KeeperOffline
}

func (c v2KeeperConfig) migrateTimeout() time.Duration {
	if c.migrate > 0 {
		return c.migrate
	}
	return v2KeeperMigrate
}

func (c v2KeeperConfig) grow(d time.Duration) time.Duration {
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

func (c v2KeeperConfig) spread(d time.Duration) time.Duration {
	if c.jitter != nil {
		return c.jitter(d)
	}
	return jitter(d)
}

func (c v2KeeperConfig) nowTime() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c v2KeeperConfig) liveSessions() int {
	if c.sessions != nil {
		return c.sessions()
	}
	return 0
}

func (c v2KeeperConfig) appBackground() v2node.Background {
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

// v2Keeper keeps the runtime connected: while no live sessions remain it redials the cards of
// the peer store and then the bootstrap entries, with exponential backoff and jitter. A change of
// the interface snapshot migrates live sessions through Runtime.NetworkChanged and retries at
// once. Nothing here logs an address.
type v2Keeper struct {
	cfg v2KeeperConfig

	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	seen    bool
	lastFP  string
	up      bool
	state   v2LinkStatus
	backoff time.Duration
	next    time.Time
	running bool
	logged  string
	// attempts are the start times of the dial runs, pruned to the last minute.
	attempts []time.Time
	// work counts the goroutines the keeper starts: the watcher, the dial runs and the
	// migrations. Stop waits for all of them, bounded by the migrate timeout.
	work atomic.Int32
}

func newV2Keeper(cfg v2KeeperConfig) *v2Keeper { return &v2Keeper{cfg: cfg} }

// start begins the watcher. It is idempotent: a second call during a run does nothing.
func (k *v2Keeper) start(ctx context.Context) {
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
		k.step(runctx, k.cfg.nowTime())
		t := time.NewTicker(k.cfg.tick())
		defer t.Stop()
		for {
			select {
			case <-runctx.Done():
				return
			case <-t.C:
				k.step(runctx, k.cfg.nowTime())
			}
		}
	})
}

// run starts one goroutine of the keeper and counts it both in wg and in work: Stop can then wait
// for every goroutine, not only the watcher, with a bound of its own.
func (k *v2Keeper) run(fn func()) {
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
func (k *v2Keeper) stop() {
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
func (k *v2Keeper) waitWork(d time.Duration) bool {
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
func (k *v2Keeper) step(ctx context.Context, now time.Time) {
	if k == nil || k.cfg.probe == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	fp, up := k.cfg.probe.Snapshot()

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

	k.mu.Lock()
	k.seen, k.lastFP, k.up = true, fp, up
	sessions := k.cfg.liveSessions()
	background := k.cfg.appBackground()

	dial := false
	switch {
	case sessions > 0:
		k.state = v2LinkStatus{State: v2LinkConnected, Sessions: sessions}
		k.backoff, k.next = 0, time.Time{}
	case background == v2node.BackgroundSuspended:
		k.state = v2LinkStatus{State: v2LinkOffline, Reason: v2ReasonBackground}
		k.next = now.Add(k.cfg.offline())
	case !up:
		k.state = v2LinkStatus{State: v2LinkOffline, Reason: v2ReasonNetwork}
		k.next = now.Add(k.cfg.offline())
	case !route:
		k.state = v2LinkStatus{State: v2LinkNoEntry}
		k.backoff, k.next = 0, time.Time{} // the first entry or card is dialed at once
	default:
		reason := ""
		if k.state.State == v2LinkConnecting {
			reason = k.state.Reason
		}
		if changed || cameOnline {
			reason = ""
			k.backoff, k.next = 0, now
		}
		k.state = v2LinkStatus{State: v2LinkConnecting, Reason: reason}
		// A returned uplink ignores the budget: the first dial after it must happen at once.
		budget := changed || cameOnline || k.attemptBudgetLocked(now)
		if budget && !k.running && !now.Before(k.next) {
			dial = true
			k.running = true
		}
	}
	k.mu.Unlock()

	k.logState()
	if dial {
		k.beginDial(ctx)
	}
}

func (k *v2Keeper) beginDial(ctx context.Context) {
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
func (k *v2Keeper) migrate(ctx context.Context) {
	mctx, cancel := context.WithTimeout(ctx, k.cfg.migrateTimeout())
	defer cancel()
	done := make(chan error, 1)
	k.run(func() { done <- k.cfg.networkChanged(mctx) })
	select {
	case err := <-done:
		if err != nil && k.cfg.log != nil {
			k.cfg.log.Debug("v2 link: the network change left a path unmoved", "class", v2node.DialFailureClass(err))
		}
	case <-mctx.Done():
		if k.cfg.log != nil {
			k.cfg.log.Debug("v2 link: the network change did not finish", "class", v2node.FailTimeout)
		}
	}
}

// noteAttempt records the start of a dial run and drops the attempts older than a minute: the
// offline budget of the feedback is then visible to tests and to an operator.
func (k *v2Keeper) noteAttempt() {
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
func (k *v2Keeper) attemptBudgetLocked(now time.Time) bool {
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
func (k *v2Keeper) dialNow(ctx context.Context) {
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
func (k *v2Keeper) dial(ctx context.Context) {
	dctx, cancel := context.WithTimeout(ctx, k.cfg.dialTimeout())
	defer cancel()

	end := func() {}
	if k.cfg.beginRun != nil {
		dctx, end = k.cfg.beginRun(dctx)
	}

	joined, class := 0, ""
	if k.cfg.dialCards != nil {
		joined, class = k.cfg.dialCards(dctx)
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

	end() // the pauses the run owes start before the next pass can

	now := k.cfg.nowTime()
	route := joined > 0 || k.cfg.anyRoute()
	k.mu.Lock()
	k.running = false
	switch {
	case joined > 0:
		k.backoff, k.next = 0, time.Time{}
		k.state = v2LinkStatus{State: v2LinkConnected, Sessions: joined}
	case !k.up:
		k.backoff = k.cfg.grow(k.backoff)
		k.next = now.Add(k.cfg.offline())
		k.state = v2LinkStatus{State: v2LinkOffline, Reason: v2ReasonNetwork}
	case !route:
		k.backoff, k.next = 0, time.Time{}
		k.state = v2LinkStatus{State: v2LinkNoEntry}
	default:
		k.backoff = k.cfg.grow(k.backoff)
		k.next = now.Add(k.cfg.spread(k.backoff))
		k.state = v2LinkStatus{State: v2LinkConnecting, Reason: class}
	}
	k.mu.Unlock()
	k.logState()
}

// status is the current connection state; the session count is read live so a dropped last
// session never shows as connected for longer than one tick.
func (k *v2Keeper) status() v2LinkStatus {
	if k == nil {
		return v2LinkStatus{}
	}
	k.mu.Lock()
	st := k.state
	k.mu.Unlock()
	st.Sessions = k.cfg.liveSessions()
	if st.State == v2LinkConnected && st.Sessions == 0 {
		st.State = v2LinkConnecting
	}
	return st
}

// logState reports one change: it tells onChange and writes one line. Both name the state, the
// failure class and the number of sessions — never an address, a card or a list line.
func (k *v2Keeper) logState() {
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
	if st.State == v2LinkConnected {
		attrs = append(attrs, "sessions", st.Sessions)
	}
	k.cfg.log.Info("v2 link: "+string(st.State), attrs...)
}

// ---- the stack side ------------------------------------------------------------------------

// startKeeper attaches the keeper to the running stack. It is called once, after the app layer
// started and the entry list was offered.
func (s *v2Stack) startKeeper(ctx context.Context, log *slog.Logger, onChange func(v2LinkStatus)) {
	if s == nil || s.rt == nil {
		return
	}
	s.keep = newV2Keeper(v2KeeperConfig{
		log:         log,
		now:         s.rt.Clock().Now,
		probe:       v2Interfaces{},
		sessions:    s.rt.LiveCount,
		background:  s.rt.Background,
		dialCards:   s.dialCards,
		dialEntries: s.dialEntries,
		hasRoute:    s.hasRoute,
		onChange:    onChange,
		beginRun:    s.rt.BeginDialRun,
		networkChanged: func(c context.Context) error {
			return s.rt.NetworkChanged(c, v2node.DialOpt{})
		},
	})
	s.keep.start(ctx)
}

// hasRoute says whether there is anything to dial: an entry in force or a known card.
func (s *v2Stack) hasRoute() bool {
	if s.boot != nil && len(s.boot.Entries()) > 0 {
		return true
	}
	return len(s.knownCards()) > 0
}

// linkTopic is the event bus topic of the connection state.
const linkTopic = "v2:link"

// LinkStateEvent is one change of the connection state, as the window gets it. State is "offline",
// "no-entry", "connecting" or "connected"; Reason is a failure class, never an address.
type LinkStateEvent struct {
	State    string `json:"state"`
	Reason   string `json:"reason"`
	Sessions int    `json:"sessions"`
}

func (n *NodeApi) emitLinkState(st v2LinkStatus) {
	n.emit(linkTopic, LinkStateEvent{State: string(st.State), Reason: st.Reason, Sessions: st.Sessions})
}

// OnLinkState calls cb on every change of the connection state. It returns the cancel. Events may
// arrive out of order: take one as the signal to read GetNetworkStats.
func (n *NodeApi) OnLinkState(cb func(LinkStateEvent)) func() {
	if n.node == nil || n.node.EventBus == nil {
		return func() {}
	}
	return n.node.EventBus.On(linkTopic, func(ev events.Event) {
		if e, ok := ev.Payload.(LinkStateEvent); ok {
			cb(e)
		}
	})
}

// knownCards are the peers the node already knows: the card book and the DHT routing table first,
// then the pex candidates.
func (s *v2Stack) knownCards() []*objects.Card {
	if s.rt == nil {
		return nil
	}
	cands := s.rt.RedialCandidates(v2KeeperCandidates)
	if peers := s.rt.Peers(); peers != nil {
		seen := make(map[[32]byte]bool, len(cands))
		for _, c := range cands {
			seen[c.DeviceID] = true
		}
		for _, c := range peers.DialCandidates(v2KeeperCandidates, s.rt.Clock().Now()) {
			if c == nil || seen[c.DeviceID] || len(cands) >= v2KeeperCandidates {
				continue
			}
			seen[c.DeviceID] = true
			cands = append(cands, c)
		}
	}
	return cands
}

// entryDevices are the devices the user's own entries name: a contact link or a device= line. A
// bare address names none.
func (s *v2Stack) entryDevices() map[[32]byte]bool {
	out := map[[32]byte]bool{}
	if s.boot == nil {
		return out
	}
	for _, o := range s.boot.Custom() {
		switch {
		case !o.Enabled:
		case o.Entry.Kind == bootstrap.KindCard && o.Entry.Card != nil:
			out[o.Entry.Card.DeviceID] = true
		case o.Entry.Kind == bootstrap.KindDevice:
			out[o.Entry.Device] = true
		}
	}
	return out
}

// splitCards separates the cards of the named devices from the others.
func splitCards(cands []*objects.Card, devices map[[32]byte]bool) (others, named []*objects.Card) {
	for _, c := range cands {
		switch {
		case c == nil:
		case devices[c.DeviceID]:
			named = append(named, c)
		default:
			others = append(others, c)
		}
	}
	return others, named
}

// dialCards dials the known peers and stops at the first session. Those peers are already known,
// so this is the cheapest way back. A node of the user's own entry list is left to dialEntries: it
// is dialed again as on the first entry (Explicit), and a card dial under the country policy must
// not put its carrier pair into a backoff first.
func (s *v2Stack) dialCards(ctx context.Context) (int, string) {
	if s.rt == nil {
		return 0, ""
	}
	cands, _ := splitCards(s.knownCards(), s.entryDevices())
	class := ""
	for _, c := range cands {
		if c == nil {
			continue
		}
		dctx, cancel := context.WithTimeout(ctx, v2KeeperCardDial)
		_, _, err := s.rt.Session(dctx, v2node.DeviceID(c.DeviceID), v2node.DialOpt{Card: c})
		cancel()
		if err == nil {
			return 1, ""
		}
		class = v2node.DialFailureClass(err)
	}
	return 0, class
}

// keeperHost delegates a bootstrap run to the runtime and remembers the last failure class: the
// bootstrap service itself reports only counts.
type keeperHost struct {
	rt *v2node.Runtime

	mu    sync.Mutex
	class string
}

func (h *keeperHost) note(err error) {
	if err == nil {
		return
	}
	class := v2node.DialFailureClass(err)
	if class == "" {
		return
	}
	h.noteClass(class)
}

func (h *keeperHost) noteClass(class string) {
	if class == "" {
		return
	}
	h.mu.Lock()
	h.class = class
	h.mu.Unlock()
}

func (h *keeperHost) Session(ctx context.Context, peer v2node.DeviceID, opt v2node.DialOpt) (v2node.Peer, *mux.Session, error) {
	p, s, err := h.rt.Session(ctx, peer, opt)
	h.note(err)
	return p, s, err
}

func (h *keeperHost) DialBootstrap(ctx context.Context, t v2node.BootstrapTarget, opt v2node.DialOpt) (*v2node.BootstrapResult, error) {
	res, err := h.rt.DialBootstrap(ctx, t, opt)
	h.note(err)
	return res, err
}

// dialCandidateCards follows the cards a bare bootstrap address answered with: such a card is a
// lead, not a verified peer, so it is dialed through the ordinary session path that checks it.
func dialCandidateCards(ctx context.Context, h bootstrap.Host, cands []bootstrap.Candidate) (int, string) {
	if h == nil {
		return 0, ""
	}
	class := ""
	for _, cand := range cands {
		if cand.Card == nil {
			continue
		}
		dctx, cancel := context.WithTimeout(ctx, v2KeeperCardDial)
		_, _, err := h.Session(dctx, v2node.DeviceID(cand.Card.DeviceID), v2node.DialOpt{Card: cand.Card})
		cancel()
		if err == nil {
			return 1, ""
		}
		class = v2node.DialFailureClass(err)
	}
	return 0, class
}

// dialBootstrapEntries runs one bootstrap pass over the entries and follows the cards of bare
// addresses: such a card is a lead, not a verified peer, so it is dialed through the ordinary
// session path that checks it.
func dialBootstrapEntries(ctx context.Context, h bootstrap.Host, entries []bootstrap.Entry, log *slog.Logger) (int, string) {
	rep := bootstrap.New(h, entries, time.Now).Log(log).Run(ctx)
	joined := rep.Joined
	class := ""
	if joined == 0 && len(rep.Candidates) > 0 {
		n, c := dialCandidateCards(ctx, h, rep.Candidates)
		joined += n
		class = c
	}
	return joined, class
}

// dialEntries dials the entry list, as the bootstrap service does at start; user entries stay
// Explicit and keep their own policy exemption.
func (s *v2Stack) dialEntries(ctx context.Context) (int, string) {
	if s.boot == nil || s.rt == nil {
		return 0, ""
	}
	entries := s.boot.Entries()
	if len(entries) == 0 {
		return 0, ""
	}
	h := &keeperHost{rt: s.rt}
	joined, class := dialBootstrapEntries(ctx, h, entries, s.log)
	if class != "" {
		h.noteClass(class)
	}
	h.mu.Lock()
	class = h.class
	h.mu.Unlock()
	if joined == 0 {
		// An entry line may be older than the card the node has published since: the card is the
		// last try, an ordinary dial under the policy. The class stays that of the entries.
		_, named := splitCards(s.knownCards(), s.entryDevices())
		leads := make([]bootstrap.Candidate, 0, len(named))
		for _, c := range named {
			leads = append(leads, bootstrap.Candidate{Card: c})
		}
		joined, _ = dialCandidateCards(ctx, s.rt, leads)
		if joined > 0 {
			class = ""
		}
	}
	return joined, class
}
