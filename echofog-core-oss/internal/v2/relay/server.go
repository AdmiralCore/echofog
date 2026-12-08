package relay

import (
	"bytes"
	"context"
	"crypto/hmac"
	crand "crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"math/big"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/service"
)

// DefaultPerCircuit is the default limit of the bytes one circuit carries, both ways together
// (services.md §6.5).
const DefaultPerCircuit = 4 << 30

// Limits are the relay side limits of services.md §6.5. Zero fields take the specification
// values; tests lower them.
type Limits struct {
	PerSession    int           // circuits per session (16)
	PerIP         int           // circuits per source IP (32)
	Total         int           // circuits in total (200)
	PerPair       int           // circuits per (requester, target) node pair (2)
	PerPairDgram  int           // datagram circuits per node pair (2), counted apart from the stream circuits
	Idle          time.Duration // idle circuit (5 min)
	PerCircuit    uint64        // bytes per circuit (4 GiB)
	PerPeerDay    uint64        // bytes per peer per day (16 GiB)
	RateBytes     int64         // bytes per second per peer (50 Mbit/s)
	MaxRendezvous int           // rendezvous IDs per node (256)
	// MemCapMB is the node's mem_cap_mb: a positive value allows at most 16 circuits (T6.1).
	MemCapMB    int
	SignalBytes uint64        // signal circuit size (64 KiB)
	SignalTime  time.Duration // signal circuit lifetime (2 min)
}

func (l *Limits) fill() {
	def := func(p *int, v int) {
		if *p == 0 {
			*p = v
		}
	}
	def(&l.PerSession, 16)
	def(&l.PerIP, 32)
	def(&l.Total, 200)
	def(&l.PerPair, 2)
	def(&l.PerPairDgram, 2)
	def(&l.MaxRendezvous, MaxRegisterIDs)
	if l.MemCapMB > 0 {
		l.PerSession, l.Total = min(l.PerSession, 16), min(l.Total, 16)
	}
	if l.Idle == 0 {
		l.Idle = 5 * time.Minute
	}
	if l.PerCircuit == 0 {
		l.PerCircuit = DefaultPerCircuit
	}
	if l.PerPeerDay == 0 {
		l.PerPeerDay = 16 << 30
	}
	if l.RateBytes == 0 {
		l.RateBytes = 50_000_000 / 8
	}
	if l.SignalBytes == 0 {
		l.SignalBytes = 64 << 10
	}
	if l.SignalTime == 0 {
		l.SignalTime = 2 * time.Minute
	}
}

// Peer is the authenticated session that sent a stream or datagram to R. Everything in it comes
// from R's own session with the peer, never from a frame (K8: v1 trusted an unsigned "source").
type Peer struct {
	Node   [32]byte
	Device [32]byte
	SID    [16]byte
	Remote netip.AddrPort
	// SendDatagram sends a datagram on the session with this peer.
	SendDatagram func(typ uint64, payload []byte) error
	// OfferMedia, when set, is told how many bytes of a relayed datagram are about to be sent to this
	// peer, so that the congestion window of the session's carrier does not fall below the rate the
	// relay forwards (mediaFloor): a loss on this leg would otherwise leave the media of a call on the
	// floor of a window that reads every loss as congestion. The rate is the one the sender is held to.
	OfferMedia func(n int)
}

// Target is a node connected to R that may receive circuits.
type Target interface {
	// OpenStream opens a relay/2 stream on R's session with the node.
	OpenStream(ctx context.Context) (*mux.Stream, error)
	// Listed is false for nodes whose card is unlisted: they are never served by node ID.
	Listed() bool
	// Peer identifies the session.
	Peer() Peer
}

// Directory finds the nodes connected to R.
type Directory interface {
	Lookup(node [32]byte) (Target, bool)
}

// ServerConfig configures a Server.
type ServerConfig struct {
	Directory Directory
	Clock     carrier.Clock
	// Delay draws the uniform(1, 4) s of a refusal; tests inject a short one.
	Delay func() time.Duration
	// ConnectTimeout bounds the wait for CONNECT (8 s) and REGISTER (5 s).
	ConnectTimeout  time.Duration
	RegisterTimeout time.Duration
	Limits          Limits
	// Refuse makes the server an endpoint that never relays for others: CONNECT and REGISTER end the
	// stream with CodeServiceUnsupported (metered networks and phones, platforms.md §2).
	Refuse bool
	// Incoming, when set, takes the streams whose first frame is INCOMING (R → B); the first frame is
	// passed on because it was already read.
	Incoming func(ctx context.Context, p Peer, st *mux.Stream, first frame.Frame)
	// Self, Reach and Sign serve REACH_PROBE; without Reach the relay refuses it. Reach dials the
	// asker back, Sign signs the result with the device key of the relay.
	Self  [32]byte
	Reach func(ctx context.Context, p Peer, addr netip.AddrPort, nonce [16]byte) bool
	Sign  func(msg []byte) ([]byte, error)
	// Echo, when set, takes the streams whose first frame is REACH_ECHO (R → A, on a dial back).
	Echo func(ctx context.Context, p Peer, st *mux.Stream, first frame.Frame)
	// Probe is what the relay asks of the machine for its metrics (nil: the system's own).
	Probe SysProbe
}

type sysClock struct{}

func (sysClock) Now() time.Time { return time.Now() }
func (sysClock) AfterFunc(d time.Duration, f func()) carrier.Timer {
	return time.AfterFunc(d, f)
}

type end struct {
	peer   Peer
	stream *mux.Stream
	ipKey  netip.Addr
}

type circuit struct {
	cid     uint64
	mode    uint32
	a, b    end
	created time.Time
	bytes   atomic.Uint64
	last    atomic.Int64
	done    chan struct{}
	once    sync.Once
	closing bool // one end has closed, and its place of the pair is free (under Server.mu)

	ab, ba dirMeter     // what the copying of each direction did (metrics.go)
	hit    atomic.Int32 // the limit that was hit last (hitCircuit, hitDay)
	// what the last metrics tick saw, under metrics.mu
	seen   [2]dirSeen
	seenAt time.Time
}

func (c *circuit) other(sid [16]byte) (end, bool) {
	switch sid {
	case c.a.peer.SID:
		return c.b, true
	case c.b.peer.SID:
		return c.a, true
	}
	return end{}, false
}

// Server is relay/2 on R.
type Server struct {
	cfg ServerConfig
	clk carrier.Clock

	metrics metricsState // MetricsTick

	mu       sync.Mutex
	circuits map[uint64]*circuit
	active   int // reserved or live circuits
	perSess  map[[16]byte]int
	perIP    map[netip.Addr]int
	// the same three counts for datagram circuits: one rides beside each stream circuit of a relayed session, and
	// counted together the two kinds would halve what the limits give the stream circuits
	perSessD map[[16]byte]int
	perIPD   map[netip.Addr]int
	activeD  int
	perPair  map[pairKey]int
	perPairD map[pairKey]int // datagram circuits
	closing  map[pairKey]int // stream circuits that gave up their place of the pair
	usedCIDs map[uint64]struct{}
	cidOrder []cidStamp
	day      int64
	dayBytes map[[32]byte]uint64
	dayAddr  map[[32]byte]uint64 // the same by address, under addrSalt: new keys do not make a new day
	addrSalt [32]byte
	buckets  map[[32]byte]*bucket
	pruned   time.Time // last sweep of idle buckets
	// Rendezvous registrations (AD19): rdvDays is the index of their expiry. rdvOf holds each
	// node's IDs and is the only source of a node's count; rdv is the lookup. A registration
	// ends with its day, with ForgetNode, or when its node needs the slot and has stopped naming
	// it (staleIDs); all of them go through dropRegLocked, so each one is uncounted once.
	rdv     map[[32]byte][][32]byte // rendezvous ID → registered nodes
	rdvOf   map[[32]byte]map[[32]byte]registration
	rdvDays map[uint32]map[regKey]struct{} // day → registrations that expire when it ends

	stats Stats
	// refusalsLogged are the refusals the journal has told of (metrics.go), under mu.
	refusalsLogged [3]uint64
	// tap, set by tests only, sees (and may change) every chunk R copies.
	tap func(cid uint64, sender [32]byte, b []byte)
	// probers are the nodes dialled back in the last ProbeEvery, probing the dials back at once.
	probers map[[32]byte]time.Time
	probing int
}

type regKey struct{ node, rid [32]byte }

type registration struct {
	day   uint32
	named time.Time // the last REGISTER of the node that carried the ID
}

// pairKey is a requester node and a target node; the two directions are two pairs.
type pairKey struct{ from, to [32]byte }

type cidStamp struct {
	cid uint64
	at  time.Time
}

// Stats counts what the server refused and dropped.
type Stats struct {
	Connects         atomic.Uint64 // CONNECT taken, whatever became of it
	Circuits         atomic.Int64
	Refused          atomic.Uint64
	LimitRefused     atomic.Uint64
	TargetFull       atomic.Uint64 // of Refused: the session of the target or the pair was full
	DatagramsDropped atomic.Uint64
	Violations       atomic.Uint64
	Forwarded        atomic.Uint64 // RELAY_DGRAM forwarded
	RegisterRejected atomic.Uint64 // REGISTER with a bad day or over the per-node limit
	LimitKills       atomic.Uint64 // stream circuits ended because a cap was exceeded
	KillsCircuit     atomic.Uint64 // ... of them, the circuit's own 4 GiB (or a signal circuit's)
	KillsDay         atomic.Uint64 // ... of them, the sender's budget for the day
	DgramBadFrame    atomic.Uint64 // datagrams dropped: not a frame
	DgramNoCircuit   atomic.Uint64 // ... no such datagram circuit
	DgramNotEnd      atomic.Uint64 // ... the sender is not an end of it, or the far end takes no datagrams
	DgramOverLimit   atomic.Uint64 // ... over a cap or the rate
	DgramSendFailed  atomic.Uint64 // ... the far end's session refused it
}

// NewServer returns a relay server.
func NewServer(cfg ServerConfig) *Server {
	cfg.Limits.fill()
	if cfg.Clock == nil {
		cfg.Clock = sysClock{}
	}
	if cfg.ConnectTimeout == 0 {
		cfg.ConnectTimeout = 8 * time.Second
	}
	if cfg.RegisterTimeout == 0 {
		cfg.RegisterTimeout = 5 * time.Second
	}
	if cfg.Delay == nil {
		cfg.Delay = uniformDelay
	}
	s := &Server{cfg: cfg, clk: cfg.Clock,
		circuits: map[uint64]*circuit{}, perSess: map[[16]byte]int{}, perIP: map[netip.Addr]int{}, perSessD: map[[16]byte]int{}, perIPD: map[netip.Addr]int{},
		perPair: map[pairKey]int{}, perPairD: map[pairKey]int{}, closing: map[pairKey]int{}, usedCIDs: map[uint64]struct{}{}, dayBytes: map[[32]byte]uint64{}, dayAddr: map[[32]byte]uint64{}, buckets: map[[32]byte]*bucket{},
		rdv: map[[32]byte][][32]byte{}, rdvOf: map[[32]byte]map[[32]byte]registration{},
		rdvDays: map[uint32]map[regKey]struct{}{}}
	_, _ = crand.Read(s.addrSalt[:]) // never fails
	return s
}

// Stats returns the counters.
func (s *Server) Stats() *Stats { return &s.stats }

// ActiveCircuits returns the number of live circuits.
func (s *Server) ActiveCircuits() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.circuits)
}

// uniformDelay is uniform(1, 4) seconds (services.md §6.3).
func uniformDelay() time.Duration {
	n, err := crand.Int(crand.Reader, big.NewInt(3000))
	if err != nil {
		return 4 * time.Second
	}
	return time.Second + time.Duration(n.Int64())*time.Millisecond
}

func limiter() frame.Limiter {
	sp, _ := service.Builtin(service.Relay)
	return sp.Versions[Version].Limiter()
}

func (s *Server) violation(st *mux.Stream, why string) {
	s.stats.Violations.Add(1)
	_ = st.CloseWithCode(frame.CodeProtocolViolation, why)
}

// Handle serves one relay/2 stream opened by an authenticated peer.
func (s *Server) Handle(ctx context.Context, p Peer, st *mux.Stream) {
	st.SetLimiter(limiter())
	f, err := s.readWithin(st, s.cfg.ConnectTimeout)
	if err != nil {
		st.Reset(frame.CodeProtocolViolation)
		return
	}
	if f.Type == TypeIncoming && s.cfg.Incoming != nil {
		s.cfg.Incoming(ctx, p, st, f)
		return
	}
	if f.Type == TypeReachEcho && s.cfg.Echo != nil {
		s.cfg.Echo(ctx, p, st, f)
		return
	}
	if s.cfg.Refuse && (f.Type == TypeConnect || f.Type == TypeRegister) || s.cfg.Reach == nil && f.Type == TypeReachProbe {
		st.Reset(frame.CodeServiceUnsupported)
		return
	}
	switch f.Type {
	case TypeConnect:
		c, err := ParseConnect(f.Payload)
		if err != nil {
			s.violation(st, "connect")
			return
		}
		s.handleConnect(ctx, p, st, c)
	case TypeRegister:
		r, err := ParseRegister(f.Payload)
		if err != nil {
			s.violation(st, "register")
			return
		}
		s.handleRegister(p, st, r)
	case TypeReachProbe:
		r, err := ParseReachProbe(f.Payload)
		if err != nil {
			s.violation(st, "reach probe")
			return
		}
		s.handleProbe(ctx, p, st, r)
	default:
		// Everything else is only valid on a stream R opened itself.
		s.violation(st, "unexpected frame")
	}
}

// readWithin reads the next frame, giving up after d of the server clock. The transport has its
// own (real) deadlines; the injected clock only decides when to ask for one.
func (s *Server) readWithin(st *mux.Stream, d time.Duration) (frame.Frame, error) {
	var mu sync.Mutex
	finished := false
	tm := s.clk.AfterFunc(d, func() {
		mu.Lock()
		defer mu.Unlock()
		if !finished {
			_ = st.SetReadDeadline(time.Now())
		}
	})
	f, err := st.ReadFrame()
	tm.Stop()
	mu.Lock()
	finished = true
	if err == nil {
		_ = st.SetReadDeadline(time.Time{})
	}
	mu.Unlock()
	return f, err
}

func (s *Server) wait(ctx context.Context, d time.Duration) bool {
	t := make(chan struct{})
	tm := s.clk.AfterFunc(d, func() { close(t) })
	defer tm.Stop()
	select {
	case <-t:
		return true
	case <-ctx.Done():
		return false
	}
}

// refuse answers REFUSED{unavailable} so that it leaves exactly `at` after the CONNECT, whatever
// the cause (§6.3).
func (s *Server) refuseAt(ctx context.Context, st *mux.Stream, c Connect, start time.Time, d time.Duration) {
	s.stats.Refused.Add(1)
	if rest := d - s.clk.Now().Sub(start); rest > 0 {
		if !s.wait(ctx, rest) {
			st.Reset(frame.CodePathFailed)
			return
		}
	}
	_ = st.WriteFrame(TypeRefused, 0, Refused{Req: c.Req, Target: c.Target, Reason: ReasonUnavailable}.Append(nil))
	_ = st.Close()
}

// unavailable is the one exit for every refusal that must not tell whether the target exists
// (no target, full, silent, refusing, internal error; AD20): answer after the delay, and only
// then return the requester's (and target's) slots through release (nil: the caller's defer does).
func (s *Server) unavailable(ctx context.Context, st *mux.Stream, c Connect, start time.Time, d time.Duration, release func()) {
	if release != nil {
		defer release()
	}
	s.refuseAt(ctx, st, c, start, d)
}

func (s *Server) refuseLimit(st *mux.Stream, c Connect) {
	s.stats.LimitRefused.Add(1)
	_ = st.WriteFrame(TypeRefused, 0, Refused{Req: c.Req, Target: c.Target, Reason: ReasonLimit}.Append(nil))
	_ = st.Close()
}

func (s *Server) resolve(a Peer, c Connect) (Target, bool) {
	var node [32]byte
	copy(node[:], c.Target)
	switch c.TargetKind {
	case TargetNode:
		t, ok := s.cfg.Directory.Lookup(node)
		if !ok || !t.Listed() {
			return nil, false
		}
		node = t.Peer().Node
		if node == a.Node {
			return nil, false
		}
		return t, true
	case TargetRendezvous:
		n, ok := s.registrant(node, a.Node, c.Expect)
		if !ok {
			return nil, false
		}
		if t, ok := s.cfg.Directory.Lookup(n); ok && t.Peer().Node != a.Node {
			return t, true
		}
	}
	return nil, false
}

// registrant picks the one node a rendezvous CONNECT of the node from may reach; whoever else
// registered the ID gets nothing. With expect it is the registrant whose node ID, as R
// authenticated it on that node's session, gives the tag: every registrant is looked at, so
// registering first takes nothing. Without expect it is the only registrant besides from. An ID
// that two other nodes hold is a shared secret or a squatted one, R cannot tell which node is
// meant, and nobody is called (fail closed).
func (s *Server) registrant(rid, from [32]byte, expect []byte) ([32]byte, bool) {
	s.mu.Lock()
	s.expireLocked()
	nodes := slices.Clone(s.rdv[rid])
	s.mu.Unlock()
	var only [32]byte
	others := 0
	for _, n := range nodes {
		if n == from {
			continue
		}
		if len(expect) == 0 {
			only, others = n, others+1
			continue
		}
		if tag := ExpectTag(rid, n); hmac.Equal(tag[:], expect) {
			return n, true
		}
	}
	return only, others == 1
}

// sourceOf is the source a peer counts under for the per-IP limit. A peer whose address is not known
// has none: counting them together would give all of them one budget, which the first circuits would
// use up for the whole relay.
func sourceOf(p Peer) (netip.Addr, bool) {
	if !p.Remote.IsValid() {
		return netip.Addr{}, false
	}
	return ipKey(p.Remote.Addr()), true
}

// ipKey is the unit the per-IP limit counts: an IPv4 address, or the /64 of an IPv6 one (a host
// owns a whole /64, so counting single addresses would give it no limit; T2.4-fix1 A-4).
func ipKey(a netip.Addr) netip.Addr {
	a = a.Unmap()
	if a.Is6() {
		return netip.PrefixFrom(a, 64).Masked().Addr()
	}
	return a
}

// reserveRequester counts a circuit against the requester's session, source IP and the relay's
// total, before the target is looked up and whatever the target is. The limit is therefore
// answered the same way for present and absent targets (§6.3: a prober learns nothing).
func (s *Server) reserveRequester(a Peer, mode uint32) bool {
	ip, known := sourceOf(a)
	s.mu.Lock()
	defer s.mu.Unlock()
	lim := s.cfg.Limits
	perSess, perIP, active := s.counts(mode)
	if perSess[a.SID] >= lim.PerSession || (known && perIP[ip] >= lim.PerIP) || *active >= lim.Total {
		return false
	}
	perSess[a.SID]++
	if known {
		perIP[ip]++
	}
	*active++
	return true
}

// counts are the per-session, per-IP and total counts of the kind of circuit mode names: datagram circuits are
// counted apart from stream circuits. s.mu must be held.
func (s *Server) counts(mode uint32) (map[[16]byte]int, map[netip.Addr]int, *int) {
	if mode == ModeDatagram {
		return s.perSessD, s.perIPD, &s.activeD
	}
	return s.perSess, s.perIP, &s.active
}

// reserveTarget counts the circuit against the target's session and against the pair of nodes. A
// full target or pair is not distinguishable from an absent target (the caller answers
// "unavailable"): "limit" for a pair would tell that two rendezvous IDs lead to one node.
func (s *Server) reserveTarget(a, b Peer, mode uint32) bool {
	pair := pairKey{a.Node, b.Node}
	s.mu.Lock()
	defer s.mu.Unlock()
	pairs, limit := s.perPair, s.cfg.Limits.PerPair
	perSess, _, _ := s.counts(mode)
	if mode == ModeDatagram {
		// a datagram circuit rides beside a stream circuit of the pair, and the stream circuit is renewed
		// beside the old one: they do not take each other's places
		pairs, limit = s.perPairD, s.cfg.Limits.PerPairDgram
	}
	if perSess[b.SID] >= s.cfg.Limits.PerSession || pairs[pair] >= limit {
		return false
	}
	perSess[b.SID]++
	pairs[pair]++
	return true
}

func (s *Server) release(c *circuit) {
	ip, known := sourceOf(c.a.peer)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.circuits, c.cid)
	perSess, perIP, active := s.counts(c.mode)
	*active--
	dec := func(sid [16]byte) {
		if perSess[sid]--; perSess[sid] <= 0 {
			delete(perSess, sid)
		}
	}
	dec(c.a.peer.SID)
	dec(c.b.peer.SID)
	pair := pairKey{c.a.peer.Node, c.b.peer.Node}
	pairs := s.perPair
	switch {
	case c.mode == ModeDatagram:
		pairs = s.perPairD
	case c.closing:
		pairs = s.closing
	}
	if pairs[pair]--; pairs[pair] <= 0 {
		delete(pairs, pair)
	}
	if !known {
		return
	}
	if perIP[ip]--; perIP[ip] <= 0 {
		delete(perIP, ip)
	}
}

// leavePair frees the place of a circuit one end of which has closed, so that the two ends can
// open another before the second direction is over. A pair has no more such circuits than its limit.
func (s *Server) leavePair(c *circuit) {
	pair := pairKey{c.a.peer.Node, c.b.peer.Node}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.closing || s.closing[pair] >= s.cfg.Limits.PerPair {
		return
	}
	c.closing = true
	s.closing[pair]++
	if s.perPair[pair]--; s.perPair[pair] <= 0 {
		delete(s.perPair, pair)
	}
}

// maxRememberedCIDs bounds the 24-hour memory of circuit IDs; with 62-bit IDs a repeat after an
// early eviction is negligible.
const maxRememberedCIDs = 1 << 18

// forgetCID releases the ID of a circuit that never connected: nobody holds it.
func (s *Server) forgetCID(cid uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.usedCIDs, cid)
	for i := len(s.cidOrder) - 1; i >= 0; i-- {
		if s.cidOrder[i].cid == cid {
			s.cidOrder = append(s.cidOrder[:i], s.cidOrder[i+1:]...)
			break
		}
	}
}

// newCID draws a random 64-bit circuit ID unused for 24 hours (§6.2).
func (s *Server) newCID() (uint64, error) {
	now := s.clk.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.cidOrder) > 0 && now.Sub(s.cidOrder[0].at) > 24*time.Hour {
		delete(s.usedCIDs, s.cidOrder[0].cid)
		s.cidOrder = s.cidOrder[1:]
	}
	for i := 0; i < 8; i++ {
		var b [8]byte
		if _, err := crand.Read(b[:]); err != nil {
			return 0, err
		}
		cid := binary.BigEndian.Uint64(b[:]) & MaxCID
		if _, used := s.usedCIDs[cid]; cid == 0 || used {
			continue
		}
		s.usedCIDs[cid] = struct{}{}
		s.cidOrder = append(s.cidOrder, cidStamp{cid, now})
		if len(s.cidOrder) > maxRememberedCIDs { // a flood of circuits cannot grow it without bound
			delete(s.usedCIDs, s.cidOrder[0].cid)
			s.cidOrder = s.cidOrder[1:]
		}
		return cid, nil
	}
	return 0, errors.New("relay: no free circuit id")
}

func (s *Server) handleConnect(ctx context.Context, a Peer, st *mux.Stream, c Connect) {
	s.stats.Connects.Add(1)
	start := s.clk.Now()
	delay := s.cfg.Delay()
	if c.Mode < ModeStream || c.Mode > ModeSignal || c.TargetKind > TargetRendezvous {
		s.violation(st, "connect mode")
		return
	}
	if !s.reserveRequester(a, c.Mode) {
		s.refuseLimit(st, c)
		return
	}
	// AD20: every "unavailable" exit goes through unavailable(), which returns the slots after the
	// answer is sent; nothing is released before it, so the time the requester's slots stay taken
	// is the same for every cause.
	t, ok := s.resolve(a, c)
	if !ok {
		s.unavailable(ctx, st, c, start, delay, func() { s.unreserveRequester(a, c.Mode) })
		return
	}
	bp := t.Peer()
	if !s.reserveTarget(a, bp, c.Mode) {
		s.stats.TargetFull.Add(1) // for the journal of this node only: the requester is told nothing more
		s.unavailable(ctx, st, c, start, delay, func() { s.unreserveRequester(a, c.Mode) })
		return
	}
	cid, err := s.newCID()
	if err != nil {
		s.unavailable(ctx, st, c, start, delay, func() { s.unreserve(a, bp, c.Mode) })
		return
	}
	cir := &circuit{cid: cid, mode: c.Mode, created: start, done: make(chan struct{}),
		a: end{peer: a, stream: st}, b: end{peer: bp}}
	cir.last.Store(start.UnixNano())
	s.mu.Lock()
	s.circuits[cid] = cir
	s.mu.Unlock()
	s.stats.Circuits.Add(1)
	defer s.release(cir) // runs after the answer or the end of the circuit, never before

	// The wait for B ends at the refusal deadline: a target that is slow, silent, refusing or
	// unreachable looks the same to the requester as an absent one.
	bctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if rest := delay - s.clk.Now().Sub(start); rest > 0 {
		defer s.clk.AfterFunc(rest, cancel).Stop()
	} else {
		cancel()
	}
	bst, bWantsAddr, ok := s.invite(bctx, t, cir, a, c)
	if !ok {
		s.forgetCID(cid)
		s.unavailable(ctx, st, c, start, delay, nil) // the deferred release follows the answer
		return
	}
	cir.b.stream = bst
	if err := st.WriteFrame(TypeConnected, 0, Connected{Req: c.Req, CID: cid, Target: c.Target}.Append(nil)); err != nil {
		bst.Reset(frame.CodePathFailed)
		return
	}
	if err := s.exchangeAddrs(cir, c.WantAddr, bWantsAddr); err != nil {
		bst.Reset(frame.CodePathFailed)
		st.Reset(frame.CodePathFailed)
		return
	}
	s.run(ctx, cir)
}

func (s *Server) unreserve(a, b Peer, mode uint32) {
	s.release(&circuit{mode: mode, a: end{peer: a}, b: end{peer: b}})
}

// unreserveRequester returns the slot taken by reserveRequester when no circuit follows.
func (s *Server) unreserveRequester(a Peer, mode uint32) {
	ip, known := sourceOf(a)
	s.mu.Lock()
	defer s.mu.Unlock()
	perSess, perIP, active := s.counts(mode)
	*active--
	if perSess[a.SID]--; perSess[a.SID] <= 0 {
		delete(perSess, a.SID)
	}
	if !known {
		return
	}
	if perIP[ip]--; perIP[ip] <= 0 {
		delete(perIP, ip)
	}
}

// invite opens the stream to B, sends INCOMING and waits for ACCEPT. INCOMING.source is the
// node R authenticated on its session with A. It is sent only to a node the requester named
// itself, by node ID or by expect: a rendezvous CONNECT without expect says nothing about who
// holds the ID, so it must not tell that node who is calling.
func (s *Server) invite(ctx context.Context, t Target, cir *circuit, a Peer, c Connect) (*mux.Stream, bool, bool) {
	bst, err := t.OpenStream(ctx)
	if err != nil {
		return nil, false, false
	}
	bst.SetLimiter(limiter())
	inc := Incoming{CID: cir.cid, Mode: c.Mode, Target: c.Target, WantAddr: c.WantAddr}
	if c.TargetKind == TargetNode || len(c.Expect) > 0 {
		inc.Source = a.Node[:]
	}
	if err := bst.WriteFrame(TypeIncoming, 0, inc.Append(nil)); err != nil {
		bst.Reset(frame.CodePathFailed)
		return nil, false, false
	}
	type result struct {
		ok, addr bool
	}
	ch := make(chan result, 1)
	go func() {
		f, err := bst.ReadFrame()
		if err != nil {
			ch <- result{}
			return
		}
		switch f.Type {
		case TypeAccept:
			acc, err := ParseAccept(f.Payload)
			ch <- result{ok: err == nil && acc.CID == cir.cid, addr: err == nil && acc.WantAddr}
		default: // REFUSE, a wrong CID, or any other frame
			ch <- result{}
		}
	}()
	select {
	case r := <-ch:
		if r.ok {
			// B's agreement counts only when A asked: B cannot start an exchange on its own.
			return bst, r.addr && c.WantAddr, true
		}
	case <-ctx.Done():
		_ = bst.SetReadDeadline(time.Now())
	}
	bst.Reset(frame.CodeProtocolViolation)
	return nil, false, false
}

// exchangeAddrs sends PEER_ADDR (services.md §6.4 step 1) after CONNECTED, before the streams are
// spliced. A asked for it (aWants): A always gets a PEER_ADDR frame, empty unless B agreed too, so A
// can tell "B declined" from "nothing yet" without R sending B's address on A's say-so alone. B gets A's
// address only when both agreed.
func (s *Server) exchangeAddrs(c *circuit, aWants, bAgrees bool) error {
	if !aWants {
		return nil
	}
	var toA, toB []byte
	if bAgrees {
		toA = addrBytes(c.b.peer.Remote)
		toB = addrBytes(c.a.peer.Remote)
	}
	if err := c.a.stream.WriteFrame(TypePeerAddr, 0, PeerAddr{CID: c.cid, Addr: toA}.Append(nil)); err != nil {
		return err
	}
	if bAgrees {
		return c.b.stream.WriteFrame(TypePeerAddr, 0, PeerAddr{CID: c.cid, Addr: toB}.Append(nil))
	}
	return nil
}

// addrBytes encodes a network address as family(1) ‖ ip ‖ port(2), or nil when R has none to give.
func addrBytes(ap netip.AddrPort) []byte {
	if !ap.IsValid() || ap.Port() == 0 {
		return nil
	}
	return frame.AppendObservedAddr(nil, netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port()))
}

// today is the day number of the server clock (wire day = floor(unix / 86400)).
func (s *Server) today() uint32 { return uint32(s.clk.Now().Unix() / 86400) }

// expireLocked drops the registrations of finished days: a registration for day D serves the
// contacts' lookups of day D and ends with it. s.mu is held.
func (s *Server) expireLocked() {
	today := s.today()
	for day, set := range s.rdvDays {
		if day >= today {
			continue
		}
		for k := range set {
			s.dropRegLocked(k.node, k.rid)
		}
		delete(s.rdvDays, day)
	}
}

// dropRegLocked removes one registration from rdvOf, rdv and the day index.
func (s *Server) dropRegLocked(node, rid [32]byte) {
	of := s.rdvOf[node]
	e, ok := of[rid]
	if !ok {
		return
	}
	day := e.day
	delete(of, rid)
	if len(of) == 0 {
		delete(s.rdvOf, node)
	}
	if set := s.rdvDays[day]; set != nil {
		delete(set, regKey{node, rid})
		if len(set) == 0 {
			delete(s.rdvDays, day)
		}
	}
	nodes := s.rdv[rid][:0]
	for _, n := range s.rdv[rid] {
		if n != node {
			nodes = append(nodes, n)
		}
	}
	if len(nodes) == 0 {
		delete(s.rdv, rid)
	} else {
		s.rdv[rid] = nodes
	}
}

// handleRegister stores a node's rendezvous IDs for the current or the next day. A day outside
// that window, or more IDs than the node may hold, ends the stream with an error code instead of
// a REGISTERED that looks like success; the IDs that fit stay registered. There is no frame that
// removes an ID: when the node needs a slot, an ID it stopped naming gives it up (staleIDs).
func (s *Server) handleRegister(p Peer, st *mux.Stream, r Register) {
	// The exchange is short; a stalled peer must not hold the stream longer than RegisterTimeout.
	tm := s.clk.AfterFunc(s.cfg.RegisterTimeout, func() { st.Reset(frame.CodeTimeout) })
	defer tm.Stop()
	s.mu.Lock()
	s.expireLocked()
	today := s.today()
	if r.Day != today && r.Day != today+1 {
		s.mu.Unlock()
		s.stats.RegisterRejected.Add(1)
		st.Reset(frame.CodeRefused)
		return
	}
	now := s.clk.Now()
	of := s.rdvOf[p.Node]
	if of == nil {
		of = map[[32]byte]registration{}
		s.rdvOf[p.Node] = of
	}
	// First mark every ID of this frame that is already held, so that none of them looks stale
	// while the new ones look for room.
	for _, id := range r.IDs {
		rid := [32]byte(id)
		e, have := of[rid]
		if !have {
			continue
		}
		if e.day < r.Day { // renewed for a later day: move it in the index
			k := regKey{p.Node, rid}
			delete(s.rdvDays[e.day], k)
			e.day = r.Day
			s.indexLocked(r.Day, k)
		}
		e.named = now
		of[rid] = e
	}
	var stale [][32]byte
	looked, overflow := false, false
	for _, id := range r.IDs {
		rid := [32]byte(id)
		if _, have := of[rid]; have {
			continue
		}
		if len(of) >= s.cfg.Limits.MaxRendezvous {
			if !looked {
				stale, looked = staleIDs(of, r.Day, now), true
			}
			if len(stale) == 0 {
				overflow = true
				break
			}
			s.dropRegLocked(p.Node, stale[0])
			stale = stale[1:]
			s.rdvOf[p.Node] = of // dropping a node's last ID removes its entry
		}
		k := regKey{p.Node, rid}
		of[rid] = registration{day: r.Day, named: now}
		s.indexLocked(r.Day, k)
		s.rdv[rid] = append(s.rdv[rid], p.Node)
	}
	n := len(of)
	if n == 0 {
		delete(s.rdvOf, p.Node)
	}
	s.mu.Unlock()
	if overflow {
		s.stats.RegisterRejected.Add(1)
		st.Reset(frame.CodeOverloaded)
		return
	}
	_ = st.WriteFrame(TypeRegistered, 0, Registered{Req: r.Req, Count: uint32(n)}.Append(nil))
	_ = st.Close()
}

// staleAfter separates the registration rounds of a node: the frames of one round follow each
// other closer than the REGISTER timeout.
const staleAfter = RegisterTimeout

// staleIDs returns the IDs a node has stopped naming, the longest unnamed first: those whose day
// got a REGISTER of the node at least staleAfter after the last one that carried them. day and now
// are those of the REGISTER being served. The latest round of a day is therefore never stale,
// however old it is.
func staleIDs(of map[[32]byte]registration, day uint32, now time.Time) [][32]byte {
	latest := map[uint32]time.Time{day: now}
	for _, e := range of {
		if e.named.After(latest[e.day]) {
			latest[e.day] = e.named
		}
	}
	var out [][32]byte
	for rid, e := range of {
		if latest[e.day].Sub(e.named) >= staleAfter {
			out = append(out, rid)
		}
	}
	slices.SortFunc(out, func(x, y [32]byte) int {
		if c := of[x].named.Compare(of[y].named); c != 0 {
			return c
		}
		return bytes.Compare(x[:], y[:])
	})
	return out
}

func (s *Server) indexLocked(day uint32, k regKey) {
	set := s.rdvDays[day]
	if set == nil {
		set = map[regKey]struct{}{}
		s.rdvDays[day] = set
	}
	set[k] = struct{}{}
}

// Registrations is how many rendezvous IDs R holds for a node.
func (s *Server) Registrations(node [32]byte) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.rdvOf[node])
}

// ForgetNode drops the registrations of a node whose session with R ended.
func (s *Server) ForgetNode(node [32]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for rid := range s.rdvOf[node] {
		s.dropRegLocked(node, rid)
	}
}

// run carries the circuit until it ends.
func (s *Server) run(ctx context.Context, c *circuit) {
	defer c.once.Do(func() { close(c.done) })
	if c.mode == ModeDatagram {
		go s.watch(c)
		// Datagrams travel on the sessions (HandleDatagram); the two streams only anchor the
		// circuit. Nothing may arrive on them.
		s.anchor(c)
		return
	}
	da, db := c.a.stream.Detach(), c.b.stream.Detach()
	var wg sync.WaitGroup
	wg.Add(2)
	var copying atomic.Int32
	copying.Store(2)
	ended := func() { // the last direction to end ends the circuit
		if copying.Add(-1) == 0 {
			c.once.Do(func() { close(c.done) })
		} else {
			s.leavePair(c)
		}
		wg.Done()
	}
	go func() { defer ended(); s.splice(c, c.a.peer.Node, da, db, &c.ab) }()
	go func() { defer ended(); s.splice(c, c.b.peer.Node, db, da, &c.ba) }()
	s.watch(c) // on the goroutine of the circuit: it returns when the circuit is done
	wg.Wait()
	_ = da.Close()
	_ = db.Close()
}

func (s *Server) anchor(c *circuit) {
	end := make(chan struct{}, 2)
	for _, st := range []*mux.Stream{c.a.stream, c.b.stream} {
		go func(st *mux.Stream) {
			_, _ = st.ReadFrame() // any frame is a violation; EOF or reset ends the circuit
			end <- struct{}{}
		}(st)
	}
	select {
	case <-end:
	case <-c.done:
	}
	c.a.stream.Reset(frame.CodePathFailed)
	c.b.stream.Reset(frame.CodePathFailed)
}

// watch ends an idle circuit, a signal circuit past its time and any circuit past its byte cap.
func (s *Server) watch(c *circuit) {
	lim := s.cfg.Limits
	tick := min(lim.Idle, lim.SignalTime) / 4
	if tick < 5*time.Millisecond {
		tick = 5 * time.Millisecond
	}
	for {
		if !s.sleep(c, tick) {
			return
		}
		now := s.clk.Now()
		idle := now.Sub(time.Unix(0, c.last.Load())) > lim.Idle
		over := c.mode == ModeSignal && now.Sub(c.created) > lim.SignalTime
		if idle || over {
			s.kill(c)
			return
		}
	}
}

func (s *Server) kill(c *circuit) {
	c.once.Do(func() { close(c.done) })
	c.a.stream.Reset(frame.CodePathFailed)
	c.b.stream.Reset(frame.CodePathFailed)
}

// The copy buffer of one direction of a circuit.
const spliceStart, spliceMax = 4 << 10, 16 << 10

// splice copies bytes from src to dst and nothing else, counting them against the circuit, the
// sender's day and rate.
func (s *Server) splice(c *circuit, sender [32]byte, src, dst *mux.Detached, m *dirMeter) {
	// Most circuits are idle most of the time, and an anchor holds thousands: a direction starts with
	// a small buffer and takes the large one once it has filled the small one.
	buf := make([]byte, spliceStart)
	for {
		n, err := src.Read(buf)
		full := n == len(buf)
		if n > 0 {
			m.in.Add(uint64(n))
			c.last.Store(s.clk.Now().UnixNano())
			if s.tap != nil {
				s.tap(c.cid, sender, buf[:n])
			}
			v, wait := s.account(c, sender, uint64(n), false)
			if v == verdictKill {
				s.stats.LimitKills.Add(1)
				if c.hit.Load() == hitDay {
					s.stats.KillsDay.Add(1)
				} else {
					s.stats.KillsCircuit.Add(1)
				}
			}
			paceStart := s.clk.Now()
			if v == verdictKill || (wait > 0 && !s.sleep(c, wait)) {
				s.kill(c)
				return
			}
			if wait > 0 { // the time the pause took on the server's clock, not what was asked for
				m.pacedNs.Add(int64(s.clk.Now().Sub(paceStart)))
			}
			started := m.writing(n)
			_, werr := dst.Write(buf[:n])
			m.written(started, n)
			if werr != nil {
				s.kill(c)
				return
			}
		}
		if full && len(buf) < spliceMax {
			buf = make([]byte, spliceMax)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				_ = dst.CloseWrite()
			} else {
				s.kill(c)
			}
			return
		}
	}
}

type verdict int

const (
	verdictOK   verdict = iota // forward
	verdictDrop                // datagram only: over the rate or a cap, not forwarded
	verdictKill                // stream only: a cap is exceeded, the circuit ends
)

// account adds n bytes and applies the circuit, day, signal and rate limits. A stream is paced:
// the returned wait is how long the copier must pause. A datagram is never delayed (its caller is
// the read loop of the sender's session): over a limit it is dropped and not counted.
func (s *Server) account(c *circuit, sender [32]byte, n uint64, datagram bool) (verdict, time.Duration) {
	lim := s.cfg.Limits
	over := func() (verdict, time.Duration) {
		if datagram {
			return verdictDrop, 0
		}
		return verdictKill, 0
	}
	total := c.bytes.Add(n)
	if total > lim.PerCircuit || (c.mode == ModeSignal && total > lim.SignalBytes) {
		if datagram {
			c.bytes.Add(^(n - 1))
		}
		c.hit.Store(hitCircuit)
		return over()
	}
	now := s.clk.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := now.Unix() / 86400; d != s.day {
		s.day, s.dayBytes, s.dayAddr = d, map[[32]byte]uint64{}, map[[32]byte]uint64{}
	}
	from := s.addrDayKey(c, sender)
	if s.dayBytes[sender]+n > lim.PerPeerDay || s.dayAddr[from]+n > addrDayFactor*lim.PerPeerDay {
		if datagram {
			c.bytes.Add(^(n - 1))
		}
		c.hit.Store(hitDay)
		return over()
	}
	if now.Sub(s.pruned) >= time.Second {
		s.pruneBucketsLocked(now)
	}
	b := s.buckets[sender]
	if b == nil {
		b = &bucket{rate: float64(lim.RateBytes), tokens: float64(lim.RateBytes), at: now}
		s.buckets[sender] = b
	}
	if datagram {
		if !b.tryTake(now, float64(n)) {
			c.bytes.Add(^(n - 1))
			return verdictDrop, 0
		}
		s.dayBytes[sender] += n
		s.dayAddr[from] += n
		return verdictOK, 0
	}
	s.dayBytes[sender] += n
	s.dayAddr[from] += n
	return verdictOK, b.take(now, float64(n))
}

// addrDayFactor is how many nodes' days of traffic one address may send: as a network's share of the mailbox
// quota, enough for several people behind one address.
const addrDayFactor = 3

// addrDayKey is what the day of the sender's address is counted under. All ends whose address is not known
// share one count.
func (s *Server) addrDayKey(c *circuit, sender [32]byte) (key [32]byte) {
	p := c.a.peer
	if c.b.peer.Node == sender {
		p = c.b.peer
	}
	if ip, known := sourceOf(p); known {
		m := hmac.New(sha256.New, s.addrSalt[:])
		m.Write(ip.AsSlice())
		m.Sum(key[:0])
	}
	return key
}

// pruneBucketsLocked drops the buckets that have refilled: they behave exactly like no bucket.
func (s *Server) pruneBucketsLocked(now time.Time) {
	s.pruned = now
	for k, b := range s.buckets {
		if b.tokens+now.Sub(b.at).Seconds()*b.rate >= b.rate {
			delete(s.buckets, k)
		}
	}
}

type bucket struct {
	rate, tokens float64
	at           time.Time
}

// tryTake removes n tokens only if they are there.
func (b *bucket) tryTake(now time.Time, n float64) bool {
	b.tokens += now.Sub(b.at).Seconds() * b.rate
	if b.tokens > b.rate {
		b.tokens = b.rate
	}
	b.at = now
	if b.tokens < n {
		return false
	}
	b.tokens -= n
	return true
}

// take removes n tokens and returns how long the caller must wait for them (burst: one second).
func (b *bucket) take(now time.Time, n float64) time.Duration {
	b.tokens += now.Sub(b.at).Seconds() * b.rate
	if b.tokens > b.rate {
		b.tokens = b.rate
	}
	b.at = now
	b.tokens -= n
	if b.tokens >= 0 {
		return 0
	}
	return time.Duration(-b.tokens / b.rate * float64(time.Second))
}

// HandleDatagram forwards one RELAY_DGRAM received on the session of from: payload is
// `varint cid ‖ sealed` (registries.md §2). R forwards the sealed bytes unchanged to the other
// end, and only if the sender's own session is an end of the circuit: a node that guesses a
// circuit ID gets nothing (route hijack, H1).
func (s *Server) HandleDatagram(from Peer, payload []byte) {
	cid, n, err := frame.ParseVarint(payload)
	if err != nil {
		s.stats.DatagramsDropped.Add(1)
		s.stats.DgramBadFrame.Add(1)
		return
	}
	s.mu.Lock()
	c := s.circuits[cid]
	s.mu.Unlock()
	if c == nil || c.mode != ModeDatagram {
		s.stats.DatagramsDropped.Add(1)
		s.stats.DgramNoCircuit.Add(1)
		return
	}
	to, ok := c.other(from.SID)
	if !ok || to.peer.SendDatagram == nil {
		s.stats.DatagramsDropped.Add(1)
		s.stats.DgramNotEnd.Add(1)
		return
	}
	if v, _ := s.account(c, from.Node, uint64(len(payload)-n), true); v != verdictOK {
		s.stats.DatagramsDropped.Add(1)
		s.stats.DgramOverLimit.Add(1)
		return
	}
	c.last.Store(s.clk.Now().UnixNano())
	if to.peer.OfferMedia != nil {
		to.peer.OfferMedia(len(payload))
	}
	if err := to.peer.SendDatagram(frame.DgramRelay, payload); err != nil {
		s.stats.DatagramsDropped.Add(1)
		s.stats.DgramSendFailed.Add(1)
		return
	}
	s.stats.Forwarded.Add(1)
}

// sleep waits d for pacing on the server clock and reports false if the circuit ended first.
func (s *Server) sleep(c *circuit, d time.Duration) bool {
	fired := make(chan struct{})
	tm := s.clk.AfterFunc(d, func() { close(fired) })
	defer tm.Stop()
	select {
	case <-fired:
		return true
	case <-c.done:
		return false
	}
}
