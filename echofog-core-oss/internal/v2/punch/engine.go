package punch

import (
	"bytes"
	"context"
	crand "crypto/rand"
	"encoding/binary"
	mrand "math/rand/v2"
	"net/netip"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
)

// Timings of services.md §6.4.
const (
	// AttemptTime is how long one attempt (and the wait for the peer's offer) lasts.
	AttemptTime = 5 * time.Second
	// MaxAttempts is how many attempts one round makes.
	MaxAttempts = 2
	// OfferInterval is the least time between two PUNCH_OFFERs of a session, in both directions.
	OfferInterval = 30 * time.Second
	// OfferSlack is what the initiator adds to it. The answering end counts from when it received
	// the last offer: a next one with a quicker trip would come too early and get no answer.
	OfferSlack = 2 * time.Second
	// RetryMin and RetryMax bound the pause before the next round of a session that stays relayed.
	RetryMin = 90 * time.Second
	RetryMax = 150 * time.Second
	// MaxInitDatagrams is the most Init datagrams the initiator sends in one attempt.
	MaxInitDatagrams = 24
	// JunkMin..JunkMax datagrams of JunkSizeMin..JunkSizeMax bytes, JunkGapMin..JunkGapMax apart,
	// go to each target of the responder.
	JunkMin, JunkMax         = 3, 6
	JunkSizeMin, JunkSizeMax = 32, 256
	JunkGapMin, JunkGapMax   = 10 * time.Millisecond, 40 * time.Millisecond
)

// Role is the end of the session the engine runs on. The initiator of the end-to-end session is
// also the noise3 initiator (services.md §6.4 step 4).
type Role uint8

const (
	Initiator Role = iota + 1
	Responder
)

// Link is the relayed session the punch is coordinated on.
type Link interface {
	SendControl(typ uint64, flags byte, payload []byte) error
	Ping(ctx context.Context) (time.Duration, error)
}

// Net is the datagram side of the node.
type Net interface {
	// OwnAddrs are the addresses to offer (at most 4 are used): the external address of the socket
	// that Dial and the responder's listener use.
	OwnAddrs() []netip.AddrPort
	// SendJunk sends one datagram from the noise3 listener's socket to to.
	SendJunk(to netip.AddrPort, payload []byte) error
	// Dial sends fresh noise3 Init datagrams (at most budget in all) to the targets and returns the
	// first flow whose inner QUIC handshake completes, as a carrier.
	Dial(ctx context.Context, targets []netip.AddrPort, budget int) (mux.Carrier, error)
}

// Config wires an Engine to one session.
type Config struct {
	Role  Role
	Link  Link
	Net   Net
	Clock carrier.Clock
	// Rand returns a uniform value in [0, n); nil uses math/rand/v2.
	Rand func(n int64) int64
	// Rules yields the target rules (PEER_ADDR IPs and the peer card's IPs) at the time of use.
	Rules func() Rules
	// Budget limits the attempts per target IP; the engines of a node share one. Nil: one of its own.
	Budget *TargetBudget
	// Allowed reports whether punching is allowed now: same country (D21), feature path-migration
	// negotiated, profile and policy. A false answer makes the engine silent.
	Allowed func() bool
	// HasDirect reports that the session already has a direct path.
	HasDirect func() bool
	// Bind attaches the punched carrier to the session (PATH_BIND).
	Bind func(ctx context.Context, c mux.Carrier) error

	// Birthday punching (services.md §6.4.1). A nil Birthday keeps the engine on the ordinary
	// algorithm and out of the new offer fields.
	Birthday *Birthday
	// OwnNAT is this node's NAT class and observed port range (from OBSERVED_ADDR).
	OwnNAT func() NATInfo
	// OwnID and PeerID are the node IDs of the session ends: in mutual the lower one is the noise3
	// initiator.
	OwnID, PeerID [32]byte
}

// Engine coordinates hole punching on one relayed session. The initiator runs Run; both ends feed
// the control frames they receive to HandleControl.
type Engine struct {
	cfg    Config
	ctx    context.Context
	cancel context.CancelFunc
	kick   chan struct{} // Kick: something Allowed asks about has changed

	mu        sync.Mutex
	waitNonce uint64
	waitCh    chan frame.PunchOffer
	lastOffer time.Time // initiator: when our last PUNCH_OFFER went out
	lastPeer  time.Time // responder: when we last answered a PUNCH_OFFER
	answered  bool
	pend      pending
	junking   bool
}

// pending is what the responder holds between PUNCH_OFFER and PUNCH_SYNC.
type pending struct {
	nonce   uint64
	targets []netip.AddrPort
	expires time.Time
	syncs   int
	// birthday: the mode this end runs on PUNCH_SYNC and the peer's NAT as it stated it.
	mode    Mode
	peerNAT NATInfo
}

// New returns an engine.
func New(cfg Config) *Engine {
	if cfg.Rand == nil {
		cfg.Rand = func(n int64) int64 { return mrand.Int64N(n) }
	}
	if cfg.Rules == nil {
		cfg.Rules = func() Rules { return Rules{} }
	}
	if cfg.Allowed == nil {
		cfg.Allowed = func() bool { return true }
	}
	if cfg.HasDirect == nil {
		cfg.HasDirect = func() bool { return false }
	}
	if cfg.Budget == nil {
		cfg.Budget = NewTargetBudget(cfg.Clock)
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Engine{cfg: cfg, ctx: ctx, cancel: cancel, kick: make(chan struct{}, 1)}
}

// Kick tells a Run that waits because punching was not allowed to look again now. The wait after a
// round that offered stays as it is.
func (e *Engine) Kick() {
	select {
	case e.kick <- struct{}{}:
	default:
	}
}

// Close stops the junk the engine still sends. Run ends with its own context.
func (e *Engine) Close() { e.cancel() }

func (e *Engine) now() time.Time { return e.cfg.Clock.Now() }

// uniform returns a duration in [lo, hi], in whole milliseconds.
func (e *Engine) uniform(lo, hi time.Duration) time.Duration {
	span := int64((hi - lo) / time.Millisecond)
	return lo + time.Duration(e.cfg.Rand(span+1))*time.Millisecond
}

func (e *Engine) uniformInt(lo, hi int) int { return lo + int(e.cfg.Rand(int64(hi-lo+1))) }

// sleep waits d on the injected clock.
func (e *Engine) sleep(ctx context.Context, d time.Duration) error {
	return e.sleepOr(ctx, d, nil)
}

// sleepOr is sleep that also ends when wake fires.
func (e *Engine) sleepOr(ctx context.Context, d time.Duration, wake <-chan struct{}) error {
	if d <= 0 {
		return ctx.Err()
	}
	ch := make(chan struct{})
	t := e.cfg.Clock.AfterFunc(d, func() { close(ch) })
	defer t.Stop()
	select {
	case <-ch:
		return nil
	case <-wake:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-e.ctx.Done():
		return context.Canceled
	}
}

// Run is the initiator's loop: rounds of offer, sync and Init attempts until a direct path is bound,
// the session ends or ctx is cancelled. It returns nil after a successful bind or when the session
// already has a direct path.
func (e *Engine) Run(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.cfg.HasDirect() {
			return nil
		}
		wake := (<-chan struct{})(e.kick)
		if e.cfg.Allowed() {
			wake = nil
			bound, err := e.round(ctx)
			if err != nil {
				return err
			}
			if bound {
				return nil
			}
		}
		if err := e.sleepOr(ctx, e.uniform(RetryMin, RetryMax), wake); err != nil {
			return err
		}
	}
}

// round is one offer plus up to MaxAttempts Init attempts. It reports whether a carrier was bound.
func (e *Engine) round(ctx context.Context) (bool, error) {
	// PUNCH_OFFER at most once per OfferInterval per session.
	e.mu.Lock()
	wait := OfferInterval + OfferSlack - e.now().Sub(e.lastOffer)
	first := e.lastOffer.IsZero()
	e.mu.Unlock()
	if !first && wait > 0 {
		if err := e.sleep(ctx, wait); err != nil {
			return false, err
		}
	}
	nonce := randNonce()
	ch := make(chan frame.PunchOffer, 1)
	e.mu.Lock()
	e.waitNonce, e.waitCh = nonce, ch
	e.lastOffer = e.now()
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.waitNonce, e.waitCh = 0, nil
		e.mu.Unlock()
	}()

	own := e.cfg.Net.OwnAddrs()
	if len(own) > frame.MaxPunchAddrs {
		own = own[:frame.MaxPunchAddrs]
	}
	if err := e.cfg.Link.SendControl(frame.TypePunchOffer, 0, e.withNAT(e.offer(own, nonce), false, ModeOrdinary).Append(nil)); err != nil {
		return false, nil // the session cannot carry it now; the next round retries
	}
	// The peer's answer: the same nonce, within one attempt time.
	waitCtx, cancelWait := context.WithCancel(ctx)
	stopWait := e.cfg.Clock.AfterFunc(AttemptTime, cancelWait)
	var peer frame.PunchOffer
	select {
	case peer = <-ch:
	case <-waitCtx.Done():
	}
	stopWait.Stop()
	cancelWait()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if peer.Nonce != nonce {
		return false, nil
	}
	e.takeMask(peer.Mask)
	targets := FilterTargets(peer.Addrs, e.cfg.Rules())
	if len(targets) == 0 {
		return false, nil
	}
	mode := ModeOrdinary
	if e.bdOn() {
		mode = e.pickMode(peer)
		if mode == ModeNone {
			return false, nil
		}
	}
	for attempt := 0; attempt < MaxAttempts; attempt++ {
		aim := e.cfg.Budget.affordable(targets)
		if len(aim) == 0 {
			return false, nil // every address has had its attempts of this hour
		}
		pctx, cancelPing := context.WithTimeout(ctx, AttemptTime)
		rtt, err := e.cfg.Link.Ping(pctx)
		cancelPing()
		if err != nil {
			return false, ctx.Err()
		}
		if err := e.cfg.Link.SendControl(frame.TypePunchSync, 0, binary.BigEndian.AppendUint64(nil, nonce)); err != nil {
			return false, nil
		}
		// A starts after RTT/2 so that its first Init meets the junk B starts on receipt.
		if err := e.sleep(ctx, rtt/2); err != nil {
			return false, err
		}
		actx, cancel := context.WithCancel(ctx)
		limit := AttemptTime
		if mode != ModeOrdinary {
			limit += PunchWindow
		}
		stop := e.cfg.Clock.AfterFunc(limit, cancel)
		c, accepted, err := e.punchAttempt(actx, mode, aim, peer)
		stop.Stop()
		cancel()
		if accepted {
			return true, nil
		}
		if err == nil && c != nil {
			if berr := e.cfg.Bind(ctx, c); berr != nil {
				_ = c.Close()
				continue
			}
			return true, nil
		}
		if cerr := ctx.Err(); cerr != nil {
			return false, cerr
		}
	}
	return false, nil
}

func randNonce() uint64 {
	for {
		var b [8]byte
		_, _ = crand.Read(b[:])
		if v := binary.BigEndian.Uint64(b[:]); v != 0 {
			return v
		}
	}
}

// HandleControl feeds a PUNCH_OFFER or PUNCH_SYNC received on the session. Malformed frames are
// ignored.
func (e *Engine) HandleControl(f frame.Frame) {
	switch f.Type {
	case frame.TypePunchOffer:
		o, err := frame.ParsePunchOffer(f.Payload)
		if err != nil || o.Nonce == 0 {
			return
		}
		e.onOffer(o)
	case frame.TypePunchSync:
		v, err := frame.ParsePing(f.Payload)
		if err != nil {
			return
		}
		e.onSync(binary.BigEndian.Uint64(v[:]))
	}
}

func (e *Engine) onOffer(o frame.PunchOffer) {
	if e.cfg.Role == Initiator {
		// The initiator takes an offer only as the answer to its own.
		e.mu.Lock()
		ch := e.waitCh
		match := ch != nil && o.Nonce == e.waitNonce
		e.mu.Unlock()
		if match {
			select {
			case ch <- o:
			default:
			}
		}
		return
	}
	if e.cfg.Role != Responder {
		return
	}
	// F2: the cheap rate check comes before Allowed, which verifies a card and looks up countries.
	now := e.now()
	e.mu.Lock()
	limited := e.answered && now.Sub(e.lastPeer) < OfferInterval
	e.mu.Unlock()
	if limited {
		return
	}
	if !e.cfg.Allowed() {
		e.refuse(o.Nonce, now)
		return
	}
	e.mu.Lock()
	if e.answered && now.Sub(e.lastPeer) < OfferInterval {
		e.mu.Unlock()
		return
	}
	e.answered, e.lastPeer = true, now
	mode, peerNAT := ModeOrdinary, natOf(o)
	if e.bdOn() {
		mode = Choose(e.ownNAT(), peerNAT)
	}
	e.pend = pending{nonce: o.Nonce, targets: FilterTargets(o.Addrs, e.cfg.Rules()), expires: now.Add(OfferInterval), mode: mode, peerNAT: peerNAT}
	e.mu.Unlock()
	own := e.cfg.Net.OwnAddrs()
	if len(own) > frame.MaxPunchAddrs {
		own = own[:frame.MaxPunchAddrs]
	}
	e.takeMask(o.Mask)
	_ = e.cfg.Link.SendControl(frame.TypePunchOffer, 0, e.withNAT(e.offer(own, o.Nonce), true, mode).Append(nil))
}

// offer is a PUNCH_OFFER with our addresses and, beside them only, the key of the socket they lead to.
func (e *Engine) offer(own []netip.AddrPort, nonce uint64) frame.PunchOffer {
	o := frame.PunchOffer{Addrs: own, Nonce: nonce}
	if k, ok := e.cfg.Net.(Keyed); ok && len(own) > 0 {
		o.Mask = k.Mask()
	}
	return o
}

// takeMask gives the key of the peer's offer to a network that dials by one.
func (e *Engine) takeMask(mask []byte) {
	if k, ok := e.cfg.Net.(Keyed); ok {
		k.SetPeerMask(mask)
	}
}

// refuse answers an offer with an empty one: no address, nothing about this node's NAT. The peer
// does not wait for it, and does not learn which condition failed (services.md §6.4).
func (e *Engine) refuse(nonce uint64, now time.Time) {
	e.mu.Lock()
	if e.answered && now.Sub(e.lastPeer) < OfferInterval {
		e.mu.Unlock()
		return
	}
	e.answered, e.lastPeer = true, now
	e.pend = pending{}
	e.mu.Unlock()
	_ = e.cfg.Link.SendControl(frame.TypePunchOffer, 0, frame.PunchOffer{Nonce: nonce}.Append(nil))
}

func (e *Engine) onSync(nonce uint64) {
	if e.cfg.Role != Responder || nonce == 0 {
		return
	}
	now := e.now()
	e.mu.Lock()
	p := &e.pend
	if p.nonce != nonce || now.After(p.expires) || p.syncs >= MaxAttempts || e.junking || len(p.targets) == 0 {
		e.mu.Unlock()
		return
	}
	e.mu.Unlock()
	if !e.cfg.Allowed() {
		return
	}
	e.mu.Lock()
	if p.nonce != nonce || p.syncs >= MaxAttempts || e.junking {
		e.mu.Unlock()
		return
	}
	mode, peerNAT := p.mode, p.peerNAT
	if mode == ModeNone {
		e.mu.Unlock()
		return
	}
	p.syncs++
	e.junking = true
	targets := append([]netip.AddrPort(nil), p.targets...)
	e.mu.Unlock()
	if targets = e.cfg.Budget.affordable(targets); len(targets) == 0 {
		e.mu.Lock()
		e.junking = false
		e.mu.Unlock()
		return
	}
	if mode == ModeOrdinary {
		go e.junk(targets)
		return
	}
	go e.birthdayResponder(mode, targets, peerNAT)
}

// junk opens this end's NAT towards every target: JunkMin..JunkMax random datagrams, JunkGapMin..
// JunkGapMax apart, one sender per target.
func (e *Engine) junk(targets []netip.AddrPort) {
	var wg sync.WaitGroup
	for _, to := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n := e.uniformInt(JunkMin, JunkMax)
			for i := 0; i < n; i++ {
				if i > 0 && e.sleep(e.ctx, e.uniform(JunkGapMin, JunkGapMax)) != nil {
					return
				}
				buf := make([]byte, e.uniformInt(JunkSizeMin, JunkSizeMax))
				_, _ = crand.Read(buf)
				_ = e.cfg.Net.SendJunk(to, buf)
			}
		}()
	}
	wg.Wait()
	e.mu.Lock()
	e.junking = false
	e.mu.Unlock()
}

// --- birthday punching (services.md §6.4.1) ---

func (e *Engine) bdOn() bool { return e.cfg.Birthday != nil && e.cfg.Birthday.Enabled() }

func (e *Engine) ownNAT() NATInfo {
	if e.cfg.OwnNAT == nil {
		return NATInfo{Class: NATUnknown}
	}
	n := e.cfg.OwnNAT()
	if n.Class == NATUnstated {
		n.Class = NATUnknown
	}
	return n
}

// withNAT adds the birthday fields to an offer when punching is on; the answer also states the mode.
func (e *Engine) withNAT(o frame.PunchOffer, answer bool, mode Mode) frame.PunchOffer {
	if !e.bdOn() {
		return o
	}
	n := e.ownNAT()
	o.Nat = uint32(n.Class)
	if n.Class == NATSymmetric && n.Narrow() {
		o.PortLo, o.PortHi = uint32(n.Lo), uint32(n.Hi)
	}
	if n.Samples > 0 {
		o.Samples = uint32(n.Samples)
	}
	if answer {
		o.Mode = uint32(mode)
	}
	return o
}

// natOf is the NAT a peer's offer states; an offer without the fields states nothing.
func natOf(o frame.PunchOffer) NATInfo {
	n := NATInfo{Class: NATUnstated, Samples: int(min(o.Samples, 1<<20))}
	if o.Nat <= uint32(NATUnknown) {
		n.Class = NAT(o.Nat)
	}
	if o.PortLo <= 65535 && o.PortHi <= 65535 {
		n.Lo, n.Hi = uint16(o.PortLo), uint16(o.PortHi)
	}
	return n
}

// pickMode is the initiator's mode once the answer is in: the table's choice, run only when the
// responder's stated mode is the counterpart.
func (e *Engine) pickMode(answer frame.PunchOffer) Mode {
	m := Choose(e.ownNAT(), natOf(answer))
	if m == ModeOrdinary || m == ModeNone {
		return m
	}
	if !Counterpart(m, Mode(min(answer.Mode, uint32(ModeNone)))) {
		return ModeNone
	}
	return m
}

func (e *Engine) lowerID() bool { return bytes.Compare(e.cfg.OwnID[:], e.cfg.PeerID[:]) < 0 }

// initAfterHit wraps ctx with the deadline of the Init that follows a hit. The deadline runs from the
// hit and is separate from the general AttemptTime of step 6 (services.md §6.4.1): a hit caused by a
// spoofed datagram then fails within it instead of borrowing the rest of the attempt.
func (e *Engine) initAfterHit(ctx context.Context) (context.Context, context.CancelFunc) {
	ictx, cancel := context.WithCancel(ctx)
	stop := e.cfg.Clock.AfterFunc(InitAfterHit, cancel)
	return ictx, func() { stop.Stop(); cancel() }
}

// punchAttempt makes one attempt in mode. It returns the carrier to bind, or accepted when this end
// was the noise3 responder of a birthday flow (the other end binds).
func (e *Engine) punchAttempt(ctx context.Context, mode Mode, targets []netip.AddrPort, peer frame.PunchOffer) (c mux.Carrier, accepted bool, err error) {
	bd := e.cfg.Birthday
	lo, hi := uint16(min(peer.PortLo, 65535)), uint16(min(peer.PortHi, 65535))
	switch mode {
	case ModeDial:
		h, err := bd.Dial(ctx, targets[0], false)
		if err != nil {
			return nil, false, err
		}
		ictx, stopInit := e.initAfterHit(ctx)
		defer stopInit()
		c, err = bd.Net().DialFrom(ictx, h.Sock, h.Target, MaxInitDatagrams)
		return c, false, err
	case ModeSpray:
		h, err := bd.Spray(ctx, targets[0].Addr(), lo, hi)
		if err != nil {
			return nil, false, err
		}
		ictx, stopInit := e.initAfterHit(ctx)
		defer stopInit()
		c, err = e.cfg.Net.Dial(ictx, []netip.AddrPort{h.Target}, MaxInitDatagrams)
		return c, false, err
	case ModeMutual:
		h, err := bd.Mutual(ctx, targets[0].Addr(), lo, hi)
		if err != nil {
			return nil, false, err
		}
		if e.lowerID() {
			ictx, stopInit := e.initAfterHit(ctx)
			defer stopInit()
			c, err = bd.Net().DialFrom(ictx, h.Sock, h.Target, MaxInitDatagrams)
			return c, false, err
		}
		return nil, bd.Net().AcceptOn(ctx, h.Sock) == nil, nil
	}
	c, err = e.cfg.Net.Dial(ctx, targets, MaxInitDatagrams)
	return c, false, err
}

// birthdayResponder is the responder's half of a birthday attempt, started by PUNCH_SYNC.
func (e *Engine) birthdayResponder(mode Mode, targets []netip.AddrPort, peerNAT NATInfo) {
	defer func() {
		e.mu.Lock()
		e.junking = false
		e.mu.Unlock()
	}()
	if len(targets) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	stop := e.cfg.Clock.AfterFunc(PunchWindow+AttemptTime, cancel)
	defer stop.Stop()
	bd := e.cfg.Birthday
	switch mode {
	case ModeDial:
		// We are symmetric, the initiator is a cone: open sockets, and run the noise3 listener on the
		// one the initiator's spray reaches.
		if h, err := bd.Dial(ctx, targets[0], true); err == nil {
			_ = bd.Net().AcceptOn(ctx, h.Sock)
		}
	case ModeSpray:
		// We are the cone: spray the initiator's range. Its Init arrives on our listener.
		_, _ = bd.Spray(ctx, targets[0].Addr(), peerNAT.Lo, peerNAT.Hi)
	case ModeMutual:
		h, err := bd.Mutual(ctx, targets[0].Addr(), peerNAT.Lo, peerNAT.Hi)
		if err != nil {
			return
		}
		if !e.lowerID() {
			_ = bd.Net().AcceptOn(ctx, h.Sock)
			return
		}
		// The Init after the hit gets its own 3 s from the hit (services.md §6.4.1), not the rest of
		// this responder's PunchWindow+AttemptTime.
		ictx, stopInit := e.initAfterHit(ctx)
		defer stopInit()
		if c, err := bd.Net().DialFrom(ictx, h.Sock, h.Target, MaxInitDatagrams); err == nil && c != nil && e.cfg.Bind != nil {
			if e.cfg.Bind(ctx, c) != nil {
				_ = c.Close()
			}
		}
	}
}

// directCheck is how often Maintain looks whether the direct path is still there.
const directCheck = time.Second

// Maintain keeps the session on a direct path for as long as ctx lasts: it runs Run, waits while
// there is a direct path and punches again once there is none, so that a success is not remembered
// after the path has died. The offers keep their ordinary spacing (OfferInterval).
func (e *Engine) Maintain(ctx context.Context) error {
	for {
		if err := e.Run(ctx); err != nil {
			return err
		}
		for e.cfg.HasDirect() {
			if err := e.sleep(ctx, directCheck); err != nil {
				return err
			}
		}
		// a bind whose path HasDirect does not report yet, or no longer: no tighter loop than this
		if err := e.sleep(ctx, directCheck); err != nil {
			return err
		}
	}
}
