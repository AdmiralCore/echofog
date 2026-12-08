package mux

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// PathKind is a direct carrier or a relay circuit (wire.md §8).
type PathKind uint8

const (
	PathDirect PathKind = iota
	PathRelay
)

// StreamPolicy tells the session which (service, version) pairs were selected in the handshake
// and the frame limits of each. The service package implements it.
type StreamPolicy interface {
	// Limiter returns the frame limiter of streams of (service, version) and whether the pair
	// was selected for this session.
	Limiter(service, version uint64) (frame.Limiter, bool)
}

// Abuse reports a malformed or misplaced frame of a known type. Unknown types, unknown
// fields and UNSUPPORTED never produce one (versioning.md §2 rule 2).
type Abuse struct {
	Path   uint64
	Stream uint64
	Type   uint64
	Err    error
}

// Timers of the session (wire.md §7, §8.3, §10). Zero values take the spec defaults.
type Timers struct {
	KeepaliveMin time.Duration // 12 s
	KeepaliveMax time.Duration // 24 s
	// PongMin: an active path whose PING has no PONG within max(PongMin, 3 × RTT) is failing.
	PongMin time.Duration // 1 s
	// FailSilence: an active path with data or PINGs outstanding and nothing received for this
	// long is failing (wire.md §8.3).
	FailSilence time.Duration // 10 s
	PathDead    time.Duration // 60 s: no authenticated traffic
	GoAwayDrain time.Duration // 15 s
	BindTimeout time.Duration // 5 s: wait for PATH_BIND_OK (the handshake per-message wait)
	NoPathGrace time.Duration // 60 s: a session without any path is closed after this
	Tick        time.Duration // timer resolution, 500 ms (±20 % jitter, wire.md §7.1)
	// An unproven path is taken as proven after provePongs PONGs spread over ProveSpan (1 s) and
	// abandoned when that has not happened within ProveTimeout (10 s). LocalProbe is the silence
	// after which a proven local-network path with a relay path beside it is probed (1.5 s,
	// wire.md §8.6).
	ProveSpan    time.Duration
	ProveTimeout time.Duration
	LocalProbe   time.Duration
	// While datagrams go on a direct path that has a healthy relay path beside it, as the media of
	// a call does, the path is asked after CallProbe of silence (500 ms) and the timers are looked
	// at every CallTick (200 ms): the call is back on the relay within two seconds of the death of
	// the direct path, and falling back by mistake costs little (wire.md §8.6). The deadline of the
	// PONG stays max(PongMin, 3 × RTT).
	CallProbe time.Duration
	CallTick  time.Duration
	// RelayCallProbe is the same for the active relay path datagrams go on: a relay that hangs
	// closes nothing, and a call must be on another one within three seconds (1 s). It is longer
	// than CallProbe: here a mistake costs a new circuit.
	RelayCallProbe time.Duration
}

// Idle-padding quiet windows (wire.md §6.4, §9). A padding train every half a second for hours is
// a machine pattern; after a minute without data the train stops for a random while and keepalive
// PINGs, which are not periodic padding, keep the path alive (wire.md §7.1).
const (
	defaultIdlePadQuietAfter = 60 * time.Second
	defaultIdlePadPause      = 90 * time.Second
)

// DefaultTimers returns the timer set with every zero value replaced by the specification
// default (wire.md §7.1, §7.3, §8.3, §10).
func DefaultTimers() Timers {
	var t Timers
	t.fill()
	return t
}

func (t *Timers) fill() {
	def := func(d *time.Duration, v time.Duration) {
		if *d == 0 {
			*d = v
		}
	}
	def(&t.KeepaliveMin, 12*time.Second)
	def(&t.KeepaliveMax, 24*time.Second)
	def(&t.PongMin, time.Second)
	def(&t.FailSilence, 10*time.Second)
	def(&t.PathDead, 60*time.Second)
	def(&t.GoAwayDrain, 15*time.Second)
	def(&t.BindTimeout, 5*time.Second)
	def(&t.NoPathGrace, 60*time.Second)
	def(&t.Tick, 500*time.Millisecond)
	def(&t.ProveSpan, time.Second)
	def(&t.ProveTimeout, 10*time.Second)
	def(&t.LocalProbe, 1500*time.Millisecond)
	def(&t.CallProbe, 500*time.Millisecond)
	def(&t.CallTick, 200*time.Millisecond)
	def(&t.RelayCallProbe, time.Second)
}

// Config configures a session.
type Config struct {
	Keys Keys
	// Features is the negotiated feature set (the intersection, GREASE removed).
	Features []uint16
	Policy   StreamPolicy
	// MaxStreams is the number of streams each side may have open (256, wire.md §10).
	MaxStreams    int
	DatagramQueue int
	// DatagramQueueBytes bounds the payload bytes the receive queue holds (0 = DefaultDatagramQueueBytes).
	DatagramQueueBytes int
	// MaxStandby is the number of standby paths kept besides the active one (default 2,
	// wire.md §8.3). With LowPower there are none and the keepalive is uniform(40, 55) s
	// (platforms.md §2).
	MaxStandby int
	LowPower   bool
	Timers     Timers
	OnAbuse    func(Abuse)
	// WriteStall closes a stream that takes nothing of a write for this long (0 =
	// DefaultSlowReader); OpenTimeout one the peer opened and says nothing on (0 =
	// DefaultOpenTimeout). OnStall is told why such a stream was closed.
	WriteStall  time.Duration
	OpenTimeout time.Duration
	OnStall     func(reason string)
	// OnControl receives control-stream frames for other layers: OBSERVED_ADDR, CARD_UPDATE,
	// PUNCH_OFFER, PUNCH_SYNC (each only when its feature was negotiated).
	OnControl func(pathID uint64, f frame.Frame)
	// IdlePad draws the gap until the next PADDING-only frame and its payload size when the
	// idle-padding feature was negotiated (wire.md §6.4, §9). A nil function, a false result or
	// a non-positive gap disables idle padding.
	IdlePad func() (time.Duration, int, bool)
	// IdlePadQuietAfter is how long the active path may stay without data before idle padding
	// takes a random quiet window (wire.md §6.4, §9). Zero uses the default; a negative value
	// disables the pause.
	IdlePadQuietAfter time.Duration
	// IdlePadPause is the mean length of the quiet window; the window is drawn from
	// uniform(0.5×, 1.5×) of it. Zero uses the default; a negative value disables the pause.
	IdlePadPause time.Duration
	// OnPathFailed reports a path that just died. It is called without session locks held and
	// must not block; the path policy uses it to release a carrier slot or start a backoff.
	OnPathFailed func(PathFailure)
}

// PathFailure describes a path that died (wire.md §8.3): a broken carrier, an abandoned path or
// a failed liveness check.
type PathFailure struct {
	SID    [16]byte
	PathID uint64
	Kind   PathKind
	Cause  error
}

// Datagram is a received datagram (wire.md §6.5).
type Datagram struct {
	Type    uint64
	Payload []byte
	Path    uint64
	// Kind is the kind of the path the datagram arrived on.
	Kind PathKind
}

// SessionStats counts dropped input.
type SessionStats struct {
	DatagramsUnknown uint64
	DatagramsBad     uint64
	DatagramsDropped uint64
	// DatagramsDroppedBytes is the part of DatagramsDropped cut by the byte ceiling of the queue.
	DatagramsDroppedBytes uint64
	// DatagramsTooLarge counts datagrams this side refused to send because the path's carrier cannot
	// carry them (the call layer is told and may use another way).
	DatagramsTooLarge uint64
	// CarrierDatagramsLost counts datagrams that the carriers of this session lost inside
	// themselves: a full send queue, a transport that refused them, a limit that fell. It includes
	// paths that are gone.
	CarrierDatagramsLost uint64
	// GreaseSent counts the GREASE frames this side wrote (D18). It is the observable side of
	// the runtime's per-session GREASE timer.
	GreaseSent uint64
}

// RejectError: the peer refused the session after the handshake (REJECT on the control stream).
type RejectError struct{ frame.Reject }

func (e *RejectError) Error() string {
	return fmt.Sprintf("mux: session rejected: reason %d", e.Reason)
}

// GoAwayError: the session ended after GOAWAY.
type GoAwayError struct {
	frame.GoAway
	Remote bool
}

func (e *GoAwayError) Error() string {
	return fmt.Sprintf("mux: goaway code %d %q (remote %v)", e.Code, e.Reason, e.Remote)
}

type pingWait struct {
	ch   chan struct{}
	sent time.Time
}

type path struct {
	id      uint64
	kind    PathKind
	carrier Carrier
	guard   *Guard
	sealed  bool // sealed mode (wire.md §8.5)
	// pipeSeal: each stream is its own record pipe (carriers with native streams).
	pipeSeal bool
	ctrl     *Stream
	// seq is the attachment order in this session: the standby limit drops the path attached
	// first. A wall-clock timestamp is not enough: time.Now may return equal values for two
	// paths bound in the same tick, and then "oldest" would depend on map order.
	seq uint64

	lastSend atomic.Int64
	lastRecv atomic.Int64
	dead     atomic.Bool

	// guarded by Session.mu
	streams     map[*Stream]struct{}
	rtt         time.Duration
	minRTT      time.Duration // the lowest rtt measured on the path
	keepalive   time.Duration
	toldStandby bool // the peer was told on this path that we are in the background
	// bgAsked is when the last keepalive PING of the background went (unix nanoseconds; zero: none), bgWait how long
	// its answer is waited for. Under s.mu.
	bgAsked int64
	bgWait  time.Duration
	pings   map[[8]byte]*pingWait
	// failing: the path was the active path and missed a PONG or went silent with traffic
	// outstanding; it stays a standby path until it recovers or dies (wire.md §8.3).
	failing      bool
	failingSince time.Time
	// waitingSince is when the timers first saw something sent on the path that nothing has answered yet
	// (zero: nothing waits). Silence is counted from here: a path is quiet between two keepalive PINGs
	// for longer than FailSilence, and that says nothing about it. Under s.mu.
	waitingSince time.Time
	// local: a path over the local network (wire.md §8.6). unproven: it carries PING and PONG only;
	// proofSince is when it began to wait for its proof, proofs the PONGs in a row since proofFirst,
	// proving a PING of the proof in flight.
	local      bool
	unproven   bool
	proving    bool
	proofs     int
	proofFirst time.Time
	proofSince time.Time
	// lastDgram is when a datagram last went on the path, in unix nanoseconds.
	lastDgram atomic.Int64
}

func (p *path) isDead() bool { return p.dead.Load() }

// sealedDatagrams: datagrams of the path travel as SEALED datagrams (sealed mode and relay paths,
// wire.md §8.4).
func (p *path) sealedDatagrams() bool { return p.sealed || p.kind == PathRelay }
func (p *path) touchSend()            { p.lastSend.Store(time.Now().UnixNano()) }
func (p *path) touchRecv()            { p.lastRecv.Store(time.Now().UnixNano()) }

func (p *path) lastReceive() time.Time {
	t := time.Unix(0, p.lastRecv.Load())
	if c := p.carrier.LastReceive(); c.After(t) {
		t = c
	}
	return t
}

// Session is one EchoFog v2 session (handshake.md §9) carried by one or more paths.
type Session struct {
	cfg      Config
	keys     Keys
	sid      [16]byte
	sealer   *Sealer
	kPath    []byte
	features map[uint16]bool

	mu           sync.Mutex
	paths        map[uint64]*path
	active       *path
	nextPathID   uint64
	nextPathSeq  uint64
	usedPeerIDs  map[uint64]bool
	localStreams int
	peerStreams  int
	goAwayAt     time.Time
	goingAway    bool
	noPathSince  time.Time
	onFailing    atomic.Pointer[func(PathFailure)]
	onNote       atomic.Pointer[func(PathNote)]
	onStall      atomic.Pointer[func(reason string)]
	// observeSend is a test observer of frame writes (rhythm tests); nil in production.
	observeSend atomic.Pointer[func(pathID, typ uint64, at time.Time)]
	// idle padding of the active path (wire.md §6.4, §9): the gap drawn from the shape policy
	// and the instant the next padding-only frame is due.
	idlePadGap time.Duration
	idlePadAt  time.Time
	// the background (SetBackgroundKeepalive): adaptive keepalive, no idle padding
	bgOn bool
	// peerQuiet is set by the peer's STANDBY: it pings at most this far apart, and wants no PING of ours.
	peerQuiet time.Duration
	pingsOut  atomic.Int64 // PINGs this side sent
	bgKA      bgKeepalive
	// The quiet window of the padding train: while the session carries no data, padding stops
	// for a random while, then resumes (wire.md §6.4, §9).
	idlePadPauseUntil time.Time
	idlePadNextPause  time.Time
	// lastData is the last non-rhythm frame or datagram of the session: PING, PONG, GREASE and
	// PADDING do not count, so a silent session can still take a quiet window.
	lastData atomic.Int64
	closed   bool
	closeErr error
	stats    SessionStats
	goneLost uint64 // carrier datagram losses of paths that are gone (under mu)

	accept chan *Stream
	dgrams chan Datagram
	// dgramBytes is the payload bytes in dgrams: the queue is bounded by count and by bytes.
	dgramBytes atomic.Int64
	done       chan struct{}
	onClose    []func()
}

// NewSession starts a session after a handshake that ran on stream 0 of the guarded carrier.
// control is that stream 0, positioned after the handshake frames; it becomes the control stream
// of path 0. If the carrier is in sealed mode, stream 0 continues as sealed records.
func NewSession(cfg Config, g *Guard, control RawStream, kind PathKind) (*Session, error) {
	if cfg.Keys == nil {
		return nil, errors.New("mux: no session keys")
	}
	if cfg.MaxStreams == 0 {
		cfg.MaxStreams = DefaultMaxStreams
	}
	if cfg.DatagramQueue == 0 {
		cfg.DatagramQueue = DefaultDatagramQueue
	}
	if cfg.DatagramQueueBytes == 0 {
		cfg.DatagramQueueBytes = DefaultDatagramQueueBytes
	}
	if cfg.WriteStall == 0 {
		cfg.WriteStall = DefaultSlowReader
	}
	if cfg.OpenTimeout == 0 {
		cfg.OpenTimeout = DefaultOpenTimeout
	}
	if cfg.IdlePadQuietAfter == 0 {
		cfg.IdlePadQuietAfter = defaultIdlePadQuietAfter
	}
	if cfg.IdlePadPause == 0 {
		cfg.IdlePadPause = defaultIdlePadPause
	}
	if cfg.LowPower {
		cfg.MaxStandby = 0
		if cfg.Timers.KeepaliveMin == 0 && cfg.Timers.KeepaliveMax == 0 {
			cfg.Timers.KeepaliveMin, cfg.Timers.KeepaliveMax = 40*time.Second, 55*time.Second
		}
	} else if cfg.MaxStandby == 0 {
		cfg.MaxStandby = 2
	}
	cfg.Timers.fill()
	sealer, err := NewSealer(cfg.Keys)
	if err != nil {
		return nil, err
	}
	s := &Session{
		cfg:         cfg,
		keys:        cfg.Keys,
		sid:         cfg.Keys.SID(),
		sealer:      sealer,
		kPath:       PathBindKey(cfg.Keys),
		features:    map[uint16]bool{},
		paths:       map[uint64]*path{},
		usedPeerIDs: map[uint64]bool{0: true},
		accept:      make(chan *Stream, cfg.MaxStreams),
		dgrams:      make(chan Datagram, cfg.DatagramQueue),
		done:        make(chan struct{}),
	}
	for _, f := range cfg.Features {
		s.features[f] = true
	}
	s.lastData.Store(time.Now().UnixNano())
	if cfg.Keys.Initiator() {
		s.nextPathID = 2
	} else {
		s.nextPathID = 1
	}
	s.attachPath(0, kind, g, control, nil, false, false)
	go s.tickLoop()
	return s, nil
}

// SID returns the session ID.
func (s *Session) SID() [16]byte { return s.sid }

// HasFeature reports whether a feature was negotiated.
func (s *Session) HasFeature(id uint16) bool { return s.features[id] }

// GoingAway reports whether GOAWAY was sent or received: no new streams may be opened, the
// session is draining (wire.md §7.3).
func (s *Session) GoingAway() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.goingAway
}

// Done is closed when the session ends.
func (s *Session) Done() <-chan struct{} { return s.done }

// Err returns why the session ended.
func (s *Session) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeErr
}

// Stats returns a snapshot of the counters.
// LastActivity returns the most recent send or receive on any path. A session with no
// authenticated traffic for the path-dead time dies on its own (wire.md §8.3); the session
// table uses this value for its own idle policy.
func (s *Session) LastActivity() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	var last time.Time
	for _, p := range s.paths {
		for _, ns := range [2]int64{p.lastSend.Load(), p.lastRecv.Load()} {
			if ns == 0 {
				continue
			}
			if t := time.Unix(0, ns); t.After(last) {
				last = t
			}
		}
	}
	return last
}

// StreamCounts returns the number of open non-control streams opened by this side and by the
// peer. GOAWAY waits for both (wire.md §7.3).
func (s *Session) StreamCounts() (local, peer int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.localStreams, s.peerStreams
}

func (s *Session) Stats() SessionStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.stats
	st.CarrierDatagramsLost = s.goneLost
	for _, p := range s.paths {
		st.CarrierDatagramsLost += carrierLoss(p.carrier)
	}
	return st
}

// carrierLoss is what a carrier lost inside itself, 0 when it does not count.
func carrierLoss(c Carrier) uint64 {
	return LossOf(c).Total()
}

// Paths returns the IDs of the live paths and the active one.
func (s *Session) Paths() (ids []uint64, active uint64, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id := range s.paths {
		ids = append(ids, id)
	}
	if s.active != nil {
		return ids, s.active.id, true
	}
	return ids, 0, false
}

// attachPath registers a path whose stream 0 is control. pre, if set, is written in plaintext
// on stream 0 before anything else (PATH_BIND_OK), after the guard hands streams to the session.
// forceActive makes the new path active before the standby trim: a network change must keep the
// freshly bound path even on a platform with no standby slots (low_power).
// unproven marks a path of the local network that is used only after its proof (wire.md §8.6).
func (s *Session) attachPath(id uint64, kind PathKind, g *Guard, control RawStream, pre []byte, forceActive, unproven bool) (*path, error) {
	p := &path{
		id: id, kind: kind, carrier: g.c, guard: g, sealed: g.c.Sealed() || kind == PathRelay,
		streams: map[*Stream]struct{}{}, pings: map[[8]byte]*pingWait{},
		local: unproven, unproven: unproven, proofSince: time.Now(),
	}
	// Sealed mode: a byte-stream carrier seals the whole connection as one pipe; a carrier with
	// native streams (QUIC) seals each stream as its own pipe (wire.md §8.5).
	rc, carrierSeals := g.c.(interface{ StartSealing(*Sealer, uint64) })
	p.pipeSeal = p.sealed && !carrierSeals
	p.keepalive = s.drawKeepalive() // the background interval is taken at the first tick
	p.touchRecv()
	p.ctrl = s.newStream(p, control, true, true)
	p.ctrl.wmu.Lock()
	s.mu.Lock()
	p.seq = s.nextPathSeq
	s.nextPathSeq++
	s.paths[id] = p
	activate := forceActive
	if !activate && s.active != nil && s.cfg.MaxStandby == 0 {
		// No standby slots: a newly bound carrier must not be trimmed away. A direct path still
		// wins over a relay one; otherwise the newest path is the new carrier/network.
		activate = kind != PathRelay || s.active.kind != PathDirect
	}
	// An unproven path never takes the session, not even when there is nothing else: what would go
	// on it waits for its proof or for another path.
	if !p.unproven && (s.active == nil || activate || better(p, s.active)) {
		s.active = p
	}
	s.noPathSince = time.Time{}
	s.mu.Unlock()
	g.bind(s, p)
	if pre != nil {
		if _, err := control.Write(pre); err != nil {
			p.ctrl.wmu.Unlock()
			s.failPath(p, err)
			return nil, err
		}
	}
	if p.sealed && carrierSeals {
		rc.StartSealing(s.sealer, id) // after PATH_BIND_OK, which leaves in plaintext
	}
	p.ctrl.wmu.Unlock()
	defer s.trimStandby()
	go s.controlLoop(p)
	go s.datagramLoop(p)
	go func() {
		select {
		case <-p.carrier.Done():
			s.failPath(p, ErrPathFailed)
		case <-s.done:
		}
	}()
	return p, nil
}

// trimStandby abandons the oldest standby paths beyond MaxStandby (wire.md §8.3). The only relay
// path is not one of them where standby paths are kept: it is the way back from any direct path, and
// a peer without a listener cannot be dialed again (§8.6).
func (s *Session) trimStandby() {
	for {
		s.mu.Lock()
		var oldest *path
		n, relays := 0, 0
		for _, q := range s.paths {
			if q.kind == PathRelay && !q.isDead() {
				relays++
			}
		}
		for _, q := range s.paths {
			if q == s.active || q.isDead() {
				continue
			}
			n++
			if q.kind == PathRelay && relays == 1 && s.cfg.MaxStandby > 0 {
				continue
			}
			if oldest == nil || q.seq < oldest.seq {
				oldest = q
			}
		}
		s.mu.Unlock()
		if n <= s.cfg.MaxStandby || oldest == nil {
			return
		}
		if s.AbandonPath(oldest.id, frame.CodeNoError) != nil {
			return
		}
	}
}

// keepaliveGapLocked (s.mu held) is the idle gap of the next keepalive PING: the adaptive one in
// the background, else a draw of the spec range.
func (s *Session) keepaliveGapLocked() time.Duration {
	if s.bgOn {
		return s.bgKA.next()
	}
	return s.drawKeepalive()
}

func (s *Session) drawKeepalive() time.Duration {
	t := s.cfg.Timers
	if t.KeepaliveMax <= t.KeepaliveMin {
		return t.KeepaliveMin
	}
	return t.KeepaliveMin + time.Duration(mrand.Int64N(int64(t.KeepaliveMax-t.KeepaliveMin)))
}

// ---- streams

// OpenStream opens a stream for (service, version) on the active path and sends OPEN.
func (s *Session) OpenStream(ctx context.Context, service, version uint64) (*Stream, error) {
	return s.OpenStreamFlags(ctx, service, version, 0)
}

// OpenStreamFlags is OpenStream with OPEN flags.
func (s *Session) OpenStreamFlags(ctx context.Context, service, version uint64, flags byte) (*Stream, error) {
	s.mu.Lock()
	switch {
	case s.closed:
		s.mu.Unlock()
		return nil, ErrSessionClosed
	case s.goingAway:
		s.mu.Unlock()
		return nil, ErrGoingAway
	case s.localStreams >= s.cfg.MaxStreams:
		s.mu.Unlock()
		return nil, ErrTooManyStreams
	case s.active == nil:
		s.mu.Unlock()
		return nil, ErrNoPath
	}
	p := s.active
	s.localStreams++
	s.mu.Unlock()
	raw, err := p.carrier.OpenStream(ctx)
	if err != nil {
		s.mu.Lock()
		s.localStreams--
		s.mu.Unlock()
		return nil, err
	}
	st := s.newStream(p, raw, true, false)
	st.open = frame.Open{Service: service, Version: version, Flags: flags}
	st.markLetters()
	if s.cfg.Policy != nil {
		st.rd.Lim, st.selected = s.cfg.Policy.Limiter(service, version)
	}
	if !s.addStream(p, st) {
		return nil, ErrPathFailed
	}
	if err := st.WriteFrame(frame.TypeOpen, 0, st.open.Append(nil)); err != nil {
		st.Reset(frame.CodeInternal)
		return nil, err
	}
	return st, nil
}

func (s *Session) addStream(p *path, st *Stream) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.isDead() {
		if st.local {
			s.localStreams--
		} else {
			s.peerStreams--
		}
		st.released = true
		return false
	}
	p.streams[st] = struct{}{}
	return true
}

func (s *Session) releaseStream(st *Stream) {
	if st.control {
		return
	}
	s.mu.Lock()
	if _, ok := st.path.streams[st]; ok {
		delete(st.path.streams, st)
		if st.local {
			s.localStreams--
		} else {
			s.peerStreams--
		}
	}
	s.mu.Unlock()
}

// AcceptStream returns the next stream the peer opened, after its OPEN. The stream may carry a
// pair that was not selected (Selected() false): the service layer answers UNSUPPORTED.
func (s *Session) AcceptStream(ctx context.Context) (*Stream, error) {
	select {
	case st := <-s.accept:
		return st, nil
	case <-s.done:
		return nil, s.Err()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// handleIncoming reads the OPEN of a stream the peer opened on path p.
func (s *Session) handleIncoming(p *path, raw RawStream) {
	st := s.newStream(p, raw, false, false)
	s.mu.Lock()
	refuse := s.peerStreams >= s.cfg.MaxStreams || s.goingAway || s.closed
	s.peerStreams++
	s.mu.Unlock()
	if !s.addStream(p, st) {
		raw.Reset(frame.CodePathFailed)
		return
	}
	// until its first frame after OPEN; stopped by spoke
	st.silence.Store(time.AfterFunc(s.cfg.OpenTimeout, func() { st.drop("silent", ErrSilent) }))
	f, err := st.rd.ReadFrame()
	for err == nil && f.Type == frame.TypePadding {
		f, err = st.rd.ReadFrame()
	}
	if err != nil {
		st.readErr(err)
		return
	}
	if f.Type != frame.TypeOpen {
		err := fmt.Errorf("%w: first frame %s is not OPEN", ErrProtocolViolation, frame.TypeName(f.Type))
		st.abuse(f.Type, err)
		st.CloseWithCode(frame.CodeProtocolViolation, "")
		return
	}
	o, err := frame.ParseOpen(f.Payload)
	if err != nil {
		st.abuse(f.Type, err)
		st.CloseWithCode(frame.CodeProtocolViolation, "")
		return
	}
	st.open = o
	st.markLetters()
	if refuse {
		st.CloseWithCode(frame.CodeRefused, "")
		return
	}
	if s.cfg.Policy != nil {
		st.rd.Lim, st.selected = s.cfg.Policy.Limiter(o.Service, o.Version)
	}
	select {
	case s.accept <- st:
	default:
		st.CloseWithCode(frame.CodeOverloaded, "")
	}
}

// ---- control stream

func (s *Session) controlLoop(p *path) {
	for {
		f, err := p.ctrl.rd.ReadFrame()
		if err != nil {
			var tl *frame.TooLargeError
			switch {
			case frame.IsUnknown(err):
				s.goAwayClose(frame.CodeUnknownFrame, err)
			case errors.As(err, &tl):
				if tl.Known {
					p.ctrl.abuse(tl.Type, err)
				}
				s.goAwayClose(frame.CodeFrameTooLarge, err)
			case err == frame.ErrNonMinimal:
				s.goAwayClose(frame.CodeProtocolViolation, err)
			default:
				// %w twice: the journal of a node classifies the carrier's error (reset, timeout).
				s.failPath(p, fmt.Errorf("%w: control stream: %w", ErrPathFailed, err))
			}
			return
		}
		p.touchRecv()
		if !s.handleControl(p, f) {
			return
		}
	}
}

func (s *Session) handleControl(p *path, f frame.Frame) bool {
	if !isRhythmFrame(f.Type) {
		s.touchData()
	}
	bad := func(err error) bool {
		p.ctrl.abuse(f.Type, err)
		s.goAwayClose(frame.CodeProtocolViolation, err)
		return false
	}
	switch f.Type {
	case frame.TypePadding:
	case frame.TypePing:
		if len(f.Payload) != 8 {
			return bad(frame.ErrMalformed)
		}
		p.ctrl.WriteFrame(frame.TypePong, 0, f.Payload)
	case frame.TypePong:
		v, err := frame.ParsePing(f.Payload)
		if err != nil {
			return bad(err)
		}
		s.mu.Lock()
		w := p.pings[v]
		delete(p.pings, v)
		s.mu.Unlock()
		if w != nil {
			close(w.ch)
		}
	case frame.TypeStandby:
		if len(f.Payload) != 2 {
			return bad(frame.ErrMalformed)
		}
		s.setPeerQuiet(time.Duration(binary.BigEndian.Uint16(f.Payload)) * time.Second)
	case frame.TypeGoAway:
		g, err := frame.ParseGoAway(f.Payload)
		if err != nil {
			return bad(err)
		}
		s.mu.Lock()
		if !s.goingAway {
			s.goingAway = true
			s.goAwayAt = time.Now()
		}
		if s.closeErr == nil {
			s.closeErr = &GoAwayError{GoAway: g, Remote: true}
		}
		s.mu.Unlock()
		s.maybeDrained()
	case frame.TypePathAbandon:
		pa, err := frame.ParsePathAbandon(f.Payload)
		if err != nil {
			return bad(err)
		}
		s.mu.Lock()
		q := s.paths[pa.PathID]
		s.mu.Unlock()
		if q != nil {
			s.failPath(q, fmt.Errorf("%w (peer code %d)", ErrPathAbandoned, pa.Code))
			if q == p {
				return false
			}
		}
	case frame.TypeReject:
		r, err := frame.ParseReject(f.Payload)
		if err != nil {
			return bad(err)
		}
		s.close(&RejectError{r})
		return false
	case frame.TypeClose:
		c, _ := frame.ParseClose(f.Payload)
		s.failPath(p, &CloseError{Code: c.Code, Reason: c.Reason, Remote: true})
		return false
	case frame.TypeObservedAddr, frame.TypeCardUpdate, frame.TypePassGrant, frame.TypePunchOffer, frame.TypePunchSync,
		frame.TypeDgramAttach:
		info, _ := frame.SessionType(f.Type)
		if !s.HasFeature(info.Feature) {
			// A frame of a feature that was not negotiated is an unknown frame here.
			if f.Ignorable() {
				return true
			}
			s.goAwayClose(frame.CodeUnknownFrame, fmt.Errorf("mux: %s without feature %#04x", info.Name, info.Feature))
			return false
		}
		switch f.Type {
		case frame.TypeObservedAddr:
			if _, err := frame.ParseObservedAddr(f.Payload); err != nil {
				return bad(err)
			}
		case frame.TypePunchSync:
			if _, err := frame.ParsePing(f.Payload); err != nil {
				return bad(err)
			}
		case frame.TypeDgramAttach:
			if _, err := frame.ParseDgramAttach(f.Payload); err != nil {
				return bad(err)
			}
		}
		if s.cfg.OnControl != nil {
			s.cfg.OnControl(p.id, f)
		}
	default:
		// HS_*, PATH_BIND*, OPEN, UNSUPPORTED, MUX_* and service-local types are not control
		// frames after the handshake.
		if f.Type >= frame.ServiceLocalMin {
			return true // unreachable: the control reader has no limiter, these are unknown
		}
		return bad(fmt.Errorf("%w: %s on the control stream", ErrProtocolViolation, frame.TypeName(f.Type)))
	}
	return true
}

// CarrierOfPath returns the carrier of a live path.
func (s *Session) CarrierOfPath(id uint64) (Carrier, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.paths[id]; p != nil && !p.isDead() {
		return p.carrier, true
	}
	return nil, false
}

// PathIDOfCarrier returns the ID of the live path that runs on a carrier.
func (s *Session) PathIDOfCarrier(c Carrier) (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, p := range s.paths {
		if p.carrier == c && !p.isDead() {
			return id, true
		}
	}
	return 0, false
}

// DatagramRoom is the largest payload of a datagram of type typ the active path takes now (0: no path).
func (s *Session) DatagramRoom(typ uint64) int {
	s.mu.Lock()
	p := s.active
	s.mu.Unlock()
	if p == nil {
		return 0
	}
	return p.datagramRoom(typ)
}

// OfferMedia reports n bytes of call media about to be sent on the active path, for a datagram that
// travels on this session on behalf of another path (a relay datagram circuit).
func (s *Session) OfferMedia(n int) {
	s.mu.Lock()
	p := s.active
	s.mu.Unlock()
	if p != nil {
		OfferMedia(p.carrier, n)
	}
}

// NativeDatagrams says whether the active path takes datagrams as such (QUIC), not inside a byte
// stream where they would wait behind its data.
func (s *Session) NativeDatagrams() bool {
	s.mu.Lock()
	p := s.active
	s.mu.Unlock()
	if p == nil {
		return false
	}
	n, ok := p.carrier.(interface{ NativeDatagrams() bool })
	return ok && n.NativeDatagrams()
}

// SendControl writes a control frame on the active path. Frames that a feature introduces are
// refused unless that feature was negotiated (versioning.md §3.3).
func (s *Session) SendControl(typ uint64, flags byte, payload []byte) error {
	if info, ok := frame.SessionType(typ); ok && info.Feature != 0 && !s.HasFeature(info.Feature) {
		return ErrFeatureNotSelected
	}
	s.mu.Lock()
	p := s.active
	s.mu.Unlock()
	if p == nil {
		return ErrNoPath
	}
	return p.ctrl.WriteFrame(typ, flags, payload)
}

// SendGrease writes a GREASE frame on the active path's control stream (D18).
func (s *Session) SendGrease() error {
	s.mu.Lock()
	p := s.active
	s.mu.Unlock()
	if p == nil {
		return ErrNoPath
	}
	if err := p.ctrl.WriteGrease(); err != nil {
		return err
	}
	s.count(func(st *SessionStats) { st.GreaseSent++ })
	return nil
}

// LowPower reports the platform profile's low_power flag of this session (platforms.md §2).
func (s *Session) LowPower() bool { return s.cfg.LowPower }

// DatagramQueueBytes is the byte ceiling of the receive datagram queue of this session.
func (s *Session) DatagramQueueBytes() int { return s.cfg.DatagramQueueBytes }

// Ping measures the RTT of the active path.
func (s *Session) Ping(ctx context.Context) (time.Duration, error) {
	s.mu.Lock()
	p := s.active
	s.mu.Unlock()
	if p == nil {
		return 0, ErrNoPath
	}
	return s.ping(ctx, p)
}

func (s *Session) ping(ctx context.Context, p *path) (time.Duration, error) {
	var v [8]byte
	rand.Read(v[:])
	start := time.Now()
	w := &pingWait{ch: make(chan struct{}), sent: start}
	s.mu.Lock()
	p.pings[v] = w
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(p.pings, v)
		s.mu.Unlock()
	}()
	s.pingsOut.Add(1)
	if err := p.ctrl.WriteFrame(frame.TypePing, 0, v[:]); err != nil {
		return 0, err
	}
	select {
	case <-w.ch:
		rtt := max(time.Since(start), 1) // a clock may be too coarse for a very short path
		s.mu.Lock()
		p.rtt = rtt
		if p.minRTT == 0 || rtt < p.minRTT {
			p.minRTT = rtt
		}
		s.mu.Unlock()
		return rtt, nil
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-s.done:
		return 0, ErrSessionClosed
	}
}

// GoAway announces the end of the session: no new streams are opened, and the session closes
// when its streams end or after the drain time (wire.md §7.3).
func (s *Session) GoAway(code uint64, reason string, retryAfter uint32) error {
	g := frame.GoAway{Code: code, Reason: reason, RetryAfter: retryAfter}
	s.mu.Lock()
	if !s.goingAway {
		s.goingAway = true
		s.goAwayAt = time.Now()
	}
	if s.closeErr == nil {
		s.closeErr = &GoAwayError{GoAway: g}
	}
	p := s.active
	s.mu.Unlock()
	var err error
	if p != nil {
		err = p.ctrl.WriteFrame(frame.TypeGoAway, 0, g.Append(nil))
	}
	s.maybeDrained()
	return err
}

func (s *Session) goAwayClose(code uint64, cause error) {
	g := frame.GoAway{Code: code}
	s.mu.Lock()
	p := s.active
	s.mu.Unlock()
	if p != nil {
		p.ctrl.WriteFrame(frame.TypeGoAway, 0, g.Append(nil))
	}
	s.close(fmt.Errorf("mux: session ended with GOAWAY{%d}: %w", code, cause))
}

func (s *Session) maybeDrained() {
	s.mu.Lock()
	drained := s.goingAway && (s.localStreams+s.peerStreams == 0 || time.Since(s.goAwayAt) >= s.cfg.Timers.GoAwayDrain)
	s.mu.Unlock()
	if drained {
		s.close(nil)
	}
}

// ---- paths

// BindPath binds a new carrier, opened by this side, to the session with PATH_BIND (wire.md
// §8.2). The carrier's stream 0 becomes a control stream of the session. It requires the
// feature path-migration. The active path is chosen by the usual preference rules.
func (s *Session) BindPath(ctx context.Context, g *Guard, kind PathKind) (uint64, error) {
	return s.bindPath(ctx, g, kind, false, false)
}

// BindPathActive is BindPath and makes the new path active before the standby trim. A network
// change uses it: with MaxStandby = 0 (low_power) the freshly bound path must not be the one
// trimmed away (wire.md §8.3, platforms.md §2).
func (s *Session) BindPathActive(ctx context.Context, g *Guard, kind PathKind) (uint64, error) {
	return s.bindPath(ctx, g, kind, true, false)
}

func (s *Session) bindPath(ctx context.Context, g *Guard, kind PathKind, activate, unproven bool) (uint64, error) {
	if !s.HasFeature(frame.FeaturePathMigration) {
		return 0, ErrFeatureNotSelected
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return 0, ErrSessionClosed
	}
	id := s.nextPathID
	s.nextPathID += 2
	s.mu.Unlock()
	c := g.c
	raw, err := c.OpenStream(ctx)
	if err != nil {
		return 0, err
	}
	mac := PathMAC(s.kPath, c.ChannelBinding(), s.sid, id, roleOf(s.keys.Initiator()))
	b := frame.AppendFrame(nil, frame.Frame{Type: frame.TypePathBind,
		Payload: frame.PathBind{SID: s.sid, PathID: id, MAC: mac}.Append(nil)})
	if _, err := raw.Write(b); err != nil {
		c.Close()
		return 0, err
	}
	dl := time.Now().Add(s.cfg.Timers.BindTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(dl) {
		dl = d
	}
	raw.SetReadDeadline(dl)
	f, err := frame.NewReader(raw, nil).ReadFrame()
	if err != nil {
		c.Close()
		return 0, fmt.Errorf("mux: PATH_BIND refused: %w", err)
	}
	ok, perr := frame.ParsePathBindOK(f.Payload)
	if f.Type != frame.TypePathBindOK || perr != nil || ok != id {
		c.Close()
		return 0, fmt.Errorf("mux: PATH_BIND: unexpected answer %s", frame.TypeName(f.Type))
	}
	raw.SetReadDeadline(time.Time{})
	if _, err := s.attachPath(id, kind, g, raw, nil, activate, unproven); err != nil {
		return 0, err
	}
	return id, nil
}

// acceptBind verifies a PATH_BIND received on stream 0 of a new carrier (wire.md §8.2): MAC over
// the new carrier's channel binding (constant time), path_id unused and of the sender's parity.
func (s *Session) acceptBind(pb frame.PathBind, cb [32]byte) bool {
	if !s.HasFeature(frame.FeaturePathMigration) {
		return false
	}
	senderInitiator := !s.keys.Initiator()
	if pb.PathID == 0 || (pb.PathID%2 == 0) != senderInitiator {
		return false
	}
	want := PathMAC(s.kPath, cb, s.sid, pb.PathID, roleOf(senderInitiator))
	if !hmacEqual(want[:], pb.MAC[:]) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.usedPeerIDs[pb.PathID] {
		return false
	}
	s.usedPeerIDs[pb.PathID] = true
	return true
}

// SetActivePath makes a live path the one this side sends on.
func (s *Session) SetActivePath(id uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.paths[id]
	if p == nil {
		return ErrNoPath
	}
	s.active = p
	return nil
}

// AbandonPath tells the peer a path will no longer be used (PATH_ABANDON on another live path)
// and closes it.
func (s *Session) AbandonPath(id, code uint64) error {
	s.mu.Lock()
	p := s.paths[id]
	var other *path
	for _, q := range s.paths {
		if q != p && !q.isDead() && (other == nil || preferred(q, other)) {
			other = q
		}
	}
	s.mu.Unlock()
	if p == nil {
		return ErrNoPath
	}
	if other == nil {
		return errors.New("mux: cannot abandon the only path")
	}
	other.ctrl.WriteFrame(frame.TypePathAbandon, 0, frame.PathAbandon{PathID: id, Code: code}.Append(nil))
	s.failPath(p, ErrPathAbandoned)
	return nil
}

// pickActiveLocked prefers direct paths over relay paths and lower RTT among them.
func (s *Session) pickActiveLocked() *path {
	var best *path
	for _, p := range s.paths {
		if p.isDead() || p.unproven {
			continue
		}
		if best == nil || preferred(p, best) {
			best = p
		}
	}
	return best
}

// preferred orders live paths for the session to send on: a proven one before an unproven one, a
// healthy one before a failing one, then by better.
func preferred(a, b *path) bool {
	if a.unproven != b.unproven {
		return b.unproven
	}
	if a.failing != b.failing {
		return b.failing
	}
	return better(a, b)
}

func better(a, b *path) bool {
	if a.kind != b.kind {
		return a.kind == PathDirect
	}
	if a.rtt != b.rtt {
		if a.rtt == 0 {
			return false
		}
		return b.rtt == 0 || a.rtt < b.rtt
	}
	return a.id < b.id
}

// failPath ends a path: its streams are reset with path-failed and services reopen them on
// another path. The session, its keys and its peer authentication survive (wire.md §8).
func (s *Session) failPath(p *path, cause error) {
	if !p.dead.CompareAndSwap(false, true) {
		return
	}
	s.mu.Lock()
	delete(s.paths, p.id)
	s.goneLost += carrierLoss(p.carrier)
	streams := make([]*Stream, 0, len(p.streams))
	for st := range p.streams {
		streams = append(streams, st)
	}
	if s.active == p {
		s.active = s.pickActiveLocked()
	}
	if len(s.paths) == 0 {
		s.noPathSince = time.Now()
	}
	s.mu.Unlock()
	for _, st := range streams {
		st.failPath()
	}
	p.carrier.Close()
	if h := s.cfg.OnPathFailed; h != nil {
		h(PathFailure{SID: s.sid, PathID: p.id, Kind: p.kind, Cause: cause})
	}
}

// ---- datagrams

// SendDatagram sends a datagram on the active path; on a sealed path it travels as a SEALED
// datagram whose plaintext is the inner datagram (wire.md §8.4–§8.5).
func (s *Session) SendDatagram(typ uint64, payload []byte) error {
	return s.SendDatagramClass(typ, payload, ClassOf(typ))
}

// SendDatagramClass is SendDatagram with the class of the datagram for the send queue of the carrier
// (audio first, upper layers of video dropped first).
func (s *Session) SendDatagramClass(typ uint64, payload []byte, class Class) error {
	s.mu.Lock()
	p := s.active
	s.mu.Unlock()
	if p == nil {
		return ErrNoPath
	}
	p.lastDgram.Store(time.Now().UnixNano())
	return s.sendDatagramOn(p, typ, payload, class)
}

// datagramRoom is the largest payload of a datagram of type typ that the carrier of p takes: its
// limit less the datagram type and, on a sealed path, the sealed wrapping (type, counter, tag).
func (p *path) datagramRoom(typ uint64) int {
	room := p.carrier.MaxDatagramSize() - frame.VarintLen(typ)
	if p.sealedDatagrams() {
		room -= frame.VarintLen(frame.DgramSealed) + sealOverhead
	}
	return max(room, 0)
}

// MaxDatagramVia is the largest payload of a datagram of type typ that SendDatagramVia sends on a
// live path of the given kind now (0: there is no such path, or its carrier takes no datagrams).
// It follows the carrier, which can only be lowered by the peer.
func (s *Session) MaxDatagramVia(kind PathKind, typ uint64) int {
	s.mu.Lock()
	p := s.pickKindLocked(kind)
	s.mu.Unlock()
	if p == nil {
		return 0
	}
	return p.datagramRoom(typ)
}

func (s *Session) sendDatagramOn(p *path, typ uint64, payload []byte, class Class) error {
	if len(payload) > p.datagramRoom(typ) {
		s.count(func(st *SessionStats) { st.DatagramsTooLarge++ })
		return ErrDatagramTooLarge
	}
	d := frame.AppendDatagram(nil, typ, payload)
	if p.sealedDatagrams() {
		sealed, err := s.sealer.Seal(nil, d, ClassDatagram, p.id, 0)
		if err != nil {
			return err
		}
		d = frame.AppendDatagram(nil, frame.DgramSealed, sealed)
	}
	if typ == frame.DgramCallAudio || typ == frame.DgramCallVideo {
		OfferMedia(p.carrier, len(d))
	}
	var err error
	if cc, ok := p.carrier.(ClassCarrier); ok {
		err = cc.SendDatagramClass(d, class)
	} else {
		err = p.carrier.SendDatagram(d)
	}
	if err != nil {
		if errors.Is(err, ErrDatagramTooLarge) {
			s.count(func(st *SessionStats) { st.DatagramsTooLarge++ })
		}
		return err
	}
	p.touchSend()
	// A PADDING datagram is rhythm, not data: it must not postpone the quiet window of the
	// sender, just as it is skipped before touchData on the receiving side (wire.md §6.4, §9).
	if typ != frame.DgramPadding {
		s.touchData()
	}
	return nil
}

// ReceiveDatagram returns the next datagram of a known type. Unknown types are dropped and
// counted, never answered (registries.md §2).
func (s *Session) ReceiveDatagram(ctx context.Context) (Datagram, error) {
	select {
	case d := <-s.dgrams:
		s.dgramBytes.Add(-int64(len(d.Payload)))
		return d, nil
	case <-s.done:
		return Datagram{}, s.Err()
	case <-ctx.Done():
		return Datagram{}, ctx.Err()
	}
}

func (s *Session) count(f func(*SessionStats)) {
	s.mu.Lock()
	f(&s.stats)
	s.mu.Unlock()
}

func (s *Session) datagramLoop(p *path) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-s.done:
		case <-p.carrier.Done():
		}
		cancel()
	}()
	for {
		d, err := p.carrier.ReceiveDatagram(ctx)
		if err != nil {
			return
		}
		typ, payload, err := frame.ParseDatagram(d)
		if err != nil {
			s.count(func(st *SessionStats) { st.DatagramsBad++ })
			continue
		}
		if p.sealedDatagrams() {
			if typ != frame.DgramSealed {
				s.count(func(st *SessionStats) { st.DatagramsBad++ })
				continue
			}
			inner, err := s.sealer.OpenDatagram(nil, payload, p.id)
			if err != nil {
				s.count(func(st *SessionStats) { st.DatagramsBad++ })
				continue
			}
			if typ, payload, err = frame.ParseDatagram(inner); err != nil || typ == frame.DgramSealed {
				s.count(func(st *SessionStats) { st.DatagramsBad++ })
				continue
			}
		}
		if typ == frame.DgramSealed && !p.sealedDatagrams() {
			s.count(func(st *SessionStats) { st.DatagramsBad++ })
			continue
		}
		p.touchRecv()
		if typ == frame.DgramPadding {
			continue
		}
		s.touchData()
		if !frame.DatagramKnown(typ) {
			s.count(func(st *SessionStats) { st.DatagramsUnknown++ })
			continue
		}
		n := int64(len(payload))
		if s.dgramBytes.Add(n) > int64(s.cfg.DatagramQueueBytes) {
			s.dgramBytes.Add(-n)
			s.count(func(st *SessionStats) { st.DatagramsDropped++; st.DatagramsDroppedBytes++ })
			continue
		}
		select {
		case s.dgrams <- Datagram{Type: typ, Payload: payload, Path: p.id, Kind: p.kind}:
		default:
			s.dgramBytes.Add(-n)
			s.count(func(st *SessionStats) { st.DatagramsDropped++ })
		}
	}
}

// ---- timers

// callMedia is how recent a datagram has to be for the path to count as carrying a call.
const callMedia = 2 * time.Second

// callOnDirectLocked says whether p is a direct path datagrams go on now, with a healthy relay path
// to fall back to. s.mu is held.
func (s *Session) callOnDirectLocked(p *path, now time.Time) bool {
	return p.kind == PathDirect && !p.isDead() && now.Sub(time.Unix(0, p.lastDgram.Load())) < callMedia && s.healthyRelayLocked()
}

// callOnRelayLocked says whether p is the active path, through a relay, and datagrams go on it now.
// s.mu is held.
func (s *Session) callOnRelayLocked(p *path, now time.Time) bool {
	return p.kind == PathRelay && p == s.active && !p.isDead() && now.Sub(time.Unix(0, p.lastDgram.Load())) < callMedia
}

// callGoing says whether a call is on a path whose death has to be noticed soon.
func (s *Session) callGoing(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.paths {
		if s.callOnDirectLocked(p, now) || s.callOnRelayLocked(p, now) {
			return true
		}
	}
	return false
}

func (s *Session) tickLoop() {
	t := time.NewTimer(jitterTick(s.cfg.Timers.Tick))
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-t.C:
		}
		s.tick(time.Now())
		every := s.cfg.Timers.Tick
		if s.callGoing(time.Now()) {
			every = min(every, s.cfg.Timers.CallTick)
		}
		t.Reset(jitterTick(every))
	}
}

// jitterTick spreads the timer resolution over ±20 % (wire.md §7.1: every periodic timer carries at
// least that much uniform jitter). Without it every keepalive and every padding frame lands on the
// same grid, which is a stable pattern in a long capture even when the intervals themselves are
// drawn from a range.
func jitterTick(d time.Duration) time.Duration {
	if d <= 0 {
		return time.Millisecond
	}
	span := int64(d / 5)
	if span <= 0 {
		return d
	}
	return d - time.Duration(span) + time.Duration(mrand.Int64N(2*span+1))
}

func (s *Session) tick(now time.Time) {
	tm := s.cfg.Timers
	s.mu.Lock()
	paths := make([]*path, 0, len(s.paths))
	for _, p := range s.paths {
		paths = append(paths, p)
	}
	active := s.active
	noPath := !s.noPathSince.IsZero() && now.Sub(s.noPathSince) >= tm.NoPathGrace
	s.mu.Unlock()
	if noPath {
		s.close(ErrNoPath)
		return
	}
	for _, p := range paths {
		last := p.lastReceive()
		silent := now.Sub(last)
		s.mu.Lock()
		dead := s.pathDeadLocked(p)
		if s.bgUnanswered(p, now) {
			dead = silent // asked in the background and not answered
		}
		s.mu.Unlock()
		if silent >= dead {
			// Dead: abandoned (PATH_ABANDON on another path when there is one).
			if s.AbandonPath(p.id, frame.CodeTimeout) != nil {
				s.failPath(p, fmt.Errorf("%w: %w: no authenticated traffic for %v", ErrPathFailed, ErrPathSilent, dead))
			}
			continue
		}
		if s.proofStep(p, now) {
			continue // an unproven path does nothing but wait for its proof
		}
		s.tellStandby(p)
		lastSend := time.Unix(0, p.lastSend.Load())
		s.mu.Lock()
		// In the background, on either side, silence is meant: no PING for what was sent last, and a path is
		// given up by pathDeadLocked only.
		quiet := (s.bgOn || s.peerQuiet > 0) && !s.callOnDirectLocked(p, now)
		// A local-network path with a relay path beside it is asked sooner: a call hears the
		// difference, and falling back by mistake costs little (wire.md §8.6).
		probeAfter := tm.FailSilence / 2
		if p.local && s.healthyRelayLocked() {
			probeAfter = min(probeAfter, tm.LocalProbe)
		}
		calling := s.callOnDirectLocked(p, now)
		if calling {
			probeAfter = min(probeAfter, tm.CallProbe)
		}
		relayCall := s.callOnRelayLocked(p, now)
		if relayCall {
			probeAfter = min(probeAfter, tm.RelayCallProbe)
		}
		pongDeadline := max(tm.PongMin, 3*p.rtt)
		overdue, pinging := false, len(p.pings) > 0
		var sent []time.Time
		for _, w := range p.pings {
			sent = append(sent, w.sent)
			if now.Sub(w.sent) > pongDeadline {
				overdue = true
			}
		}
		if relayCall {
			overdue = relayCallDead(sent, last, now, pongDeadline)
		}
		outstanding := pinging || lastSend.After(last)
		if !outstanding {
			p.waitingSince = time.Time{}
		} else if p.waitingSince.Before(last) {
			p.waitingSince = now
		}
		unanswered := outstanding && now.Sub(p.waitingSince) >= tm.FailSilence && silent >= tm.FailSilence
		probe := false
		var report *PathFailure
		var note *PathNote
		switch {
		case !quiet && (p == active || calling) && !p.failing && (overdue || unanswered):
			p.failing, p.failingSince = true, now
			note = &PathNote{SID: s.sid, Kind: p.kind, Failing: true, Trigger: "silence", Silent: silent, Threshold: tm.FailSilence, RTT: p.rtt}
			if overdue {
				note.Trigger, note.Threshold = "no-pong", pongDeadline
			}
			if next := s.pickActiveLocked(); next != nil {
				s.active = next
			}
			if p.local && s.active != p && !s.active.failing && !s.active.unproven {
				// It has to prove itself again before it is used: a path that answers now and then
				// would otherwise take the media back and forth.
				p.unproven, p.proofs, p.proofSince = true, 0, now
			}
			if !s.healthyPathLocked() {
				report = &PathFailure{SID: s.sid, PathID: p.id, Kind: p.kind,
					Cause: fmt.Errorf("%w: no authenticated traffic for %v with data outstanding", ErrPathFailed, silent.Round(time.Millisecond))}
			}
		case p.failing && last.After(p.failingSince):
			p.failing = false // recovered; it stays a standby path
			note = &PathNote{SID: s.sid, Kind: p.kind, RTT: p.rtt, After: now.Sub(p.failingSince)}
		case !quiet && (p == active || calling) && lastSend.After(last) && !pinging && silent >= probeAfter:
			// The mux has no acknowledgements: data outstanding is checked with a PING, whose
			// PONG deadline then decides.
			probe = true
		case relayCall && lastSend.After(last) && len(sent) == 1 && now.Sub(sent[0]) >= relayCallRetry && !last.After(sent[0]):
			probe = true // the second PING of relayCallDead
		}
		idle := now.Sub(last)
		if ls := now.Sub(lastSend); ls < idle {
			idle = ls
		}
		bgGap := time.Duration(0) // the idle gap of a keepalive PING in the background: what it teaches
		every := p.keepalive
		if s.bgOn && !calling {
			every = s.bgKA.next() // the interval learns while the path waits
			// what is sent keeps the NAT but tells nothing of the path: the PING goes by what was last heard, once
			idle = now.Sub(last)
			if p.bgAsked != 0 && p.lastRecv.Load() < p.bgAsked {
				idle = 0
			}
		}
		if idle >= every && (s.peerQuiet == 0 || calling) {
			if s.bgOn && !calling {
				bgGap = every
				p.bgAsked, p.bgWait = now.UnixNano(), bgAnswerWait(every)
			}
			p.keepalive = s.keepaliveGapLocked()
			probe = true
		}
		s.mu.Unlock()
		if note != nil {
			if h := s.onNote.Load(); h != nil {
				(*h)(*note)
			}
		}
		if report != nil {
			if h := s.onFailing.Load(); h != nil {
				(*h)(*report)
			}
		}
		if probe {
			go func(p *path) {
				ctx, cancel := context.WithTimeout(context.Background(), tm.PathDead)
				defer cancel()
				_, err := s.ping(ctx, p)
				if bgGap > 0 {
					s.bgLearn(bgGap, err == nil)
				}
			}(p)
		}
	}
	_ = active
	if send, p, n := s.idlePaddingDue(now); send {
		_ = p.ctrl.WritePadding(n)
	}
	s.maybeDrained()
}

// idlePaddingDue decides whether the active path owes a PADDING-only frame (wire.md §6.4, §9).
// The gap comes from the caller's shape policy; padding restarts after any traffic on the path,
// so only an idle path is padded. It is called from the tick loop.
func (s *Session) idlePaddingDue(now time.Time) (bool, *path, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.goingAway || s.cfg.IdlePad == nil || s.bgOn || s.peerQuiet > 0 ||
		!s.features[frame.FeatureIdlePadding] || s.active == nil {
		return false, nil, 0
	}
	p := s.active
	last := time.Unix(0, p.lastSend.Load())
	if r := p.lastReceive(); r.After(last) {
		last = r
	}
	if !s.idlePadAllowed(now) {
		return false, nil, 0
	}
	if s.idlePadAt.IsZero() {
		if d, _, ok := s.cfg.IdlePad(); ok && d > 0 {
			s.idlePadGap = d
			s.idlePadAt = now.Add(d)
		}
		return false, nil, 0
	}
	if now.Before(s.idlePadAt) {
		return false, nil, 0
	}
	if now.Sub(last) < s.idlePadGap {
		// Traffic happened inside the gap: the path is not idle, try again later.
		s.idlePadAt = now.Add(s.idlePadGap)
		return false, nil, 0
	}
	d, n, ok := s.cfg.IdlePad()
	if !ok || d <= 0 {
		s.idlePadGap, s.idlePadAt = 0, time.Time{}
		return false, nil, 0
	}
	s.idlePadGap, s.idlePadAt = d, now.Add(d)
	if n < 0 {
		n = 0
	}
	if n > 16384 {
		n = 16384
	}
	return true, p, n
}

// idlePadAllowed reports whether the padding train is on the air now. After IdlePadQuietAfter with
// no data it takes a random quiet window (uniform over half to one and a half of IdlePadPause),
// then resumes for another quiet span. Keepalive PINGs are exempt from the counter, so a paused
// path still proves it is alive and no path timer treats the pause as silence. Zero takes the
// default (like every zero value in Config); a negative setting disables the pause. Called with
// s.mu held.
func (s *Session) idlePadAllowed(now time.Time) bool {
	quietAfter, pause := s.cfg.IdlePadQuietAfter, s.cfg.IdlePadPause
	if quietAfter <= 0 || pause <= 0 {
		return true
	}
	lastData := time.Unix(0, s.lastData.Load())
	if now.Sub(lastData) < quietAfter {
		// Data cancels a quiet window and postpones the next one.
		s.idlePadPauseUntil = time.Time{}
		s.idlePadNextPause = lastData.Add(quietAfter)
		return true
	}
	if !s.idlePadPauseUntil.IsZero() {
		if now.Before(s.idlePadPauseUntil) {
			return false
		}
		// The quiet window ended: pad for another quiet span before the next one.
		s.idlePadPauseUntil = time.Time{}
		s.idlePadNextPause = now.Add(quietAfter)
		return true
	}
	if s.idlePadNextPause.IsZero() || !now.Before(s.idlePadNextPause) {
		s.idlePadPauseUntil = now.Add(drawIdlePadPause(pause))
		s.idlePadNextPause = time.Time{}
		return false
	}
	return true
}

// drawIdlePadPause draws a quiet window from uniform(½·mean, 1½·mean): mean/2 + uniform[0, mean].
func drawIdlePadPause(mean time.Duration) time.Duration {
	half := int64(mean / 2)
	if half <= 0 {
		return mean
	}
	return mean/2 + time.Duration(mrand.Int64N(int64(mean)+1))
}

// touchData records traffic that is not part of the keepalive/padding rhythm.
func (s *Session) touchData() { s.lastData.Store(time.Now().UnixNano()) }

// isRhythmFrame reports frames the session emits or receives on its own schedule: they must not
// postpone a padding quiet window, otherwise a session with keepalive can never go quiet.
func isRhythmFrame(typ uint64) bool {
	switch typ {
	case frame.TypePadding, frame.TypePing, frame.TypePong, frame.TypeGrease:
		return true
	}
	return false
}

// closeCarrier lets queued frames (a final GOAWAY) leave before the carrier closes, where the
// carrier supports it.
func closeCarrier(c Carrier) {
	if f, ok := c.(interface{ CloseAfterFlush(time.Duration) }); ok {
		go f.CloseAfterFlush(time.Second)
		return
	}
	c.Close()
}

// Close ends the session and all its paths.
func (s *Session) Close() error {
	s.close(ErrSessionClosed)
	return nil
}

func (s *Session) close(err error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	if s.closeErr == nil {
		s.closeErr = err
	}
	if s.closeErr == nil {
		s.closeErr = ErrSessionClosed
	}
	paths := s.paths
	s.paths = map[uint64]*path{}
	s.active = nil
	onClose := s.onClose
	close(s.done)
	s.mu.Unlock()
	for _, p := range paths {
		p.dead.Store(true)
		closeCarrier(p.carrier)
	}
	for _, f := range onClose {
		f()
	}
}

func (s *Session) addOnClose(f func()) {
	s.mu.Lock()
	closed := s.closed
	if !closed {
		s.onClose = append(s.onClose, f)
	}
	s.mu.Unlock()
	if closed {
		f()
	}
}

// ErrNoPathKind: the session has no live path of the requested kind (SendDatagramVia).
var ErrNoPathKind = errors.New("mux: session has no live path of that kind")

// PathKinds returns the number of live paths per kind.
func (s *Session) PathKinds() map[PathKind]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[PathKind]int{}
	for _, p := range s.paths {
		if !p.isDead() {
			out[p.kind]++
		}
	}
	return out
}

// SendDatagramVia sends a datagram on a live path of the given kind, never on another kind
// (T9.3: a call route that forbids direct paths must not fall back to one). Without such a path
// it returns ErrNoPathKind and sends nothing. The nonce counter is the session's one counter, so
// datagrams alternating over several paths never reuse a value (wire.md 8.4).
func (s *Session) SendDatagramVia(kind PathKind, typ uint64, payload []byte) error {
	return s.SendDatagramViaClass(kind, ClassOf(typ), typ, payload)
}

// SendDatagramViaClass is SendDatagramVia with the class of the datagram, for the send queue of the
// path's carrier: audio goes before video, the base layer before the upper layers, and the upper
// layers are what a full or late queue drops first.
func (s *Session) SendDatagramViaClass(kind PathKind, class Class, typ uint64, payload []byte) error {
	s.mu.Lock()
	p := s.pickKindLocked(kind)
	s.mu.Unlock()
	if p == nil {
		return ErrNoPathKind
	}
	p.lastDgram.Store(time.Now().UnixNano())
	return s.sendDatagramOn(p, typ, payload, class)
}

// pickKindLocked returns the best live path of a kind: a healthy one before a failing one, the
// active path if it is of the kind, else the lowest RTT.
func (s *Session) pickKindLocked(kind PathKind) *path {
	var best *path
	for _, p := range s.paths {
		if p.isDead() || p.unproven || p.kind != kind {
			continue
		}
		if best == nil || preferred(p, best) {
			best = p
		}
	}
	return best
}

// healthyPathLocked reports whether some path is neither dead nor failing nor still unproven.
func (s *Session) healthyPathLocked() bool {
	for _, p := range s.paths {
		if !p.isDead() && !p.failing && !p.unproven {
			return true
		}
	}
	return false
}

// SetOnStall sets what is told why a stream of the session was given up: "slow-reader", "silent"
// or "idle". It must not block.
func (s *Session) SetOnStall(f func(reason string)) { s.onStall.Store(&f) }

// SetOnPathFailing registers f, called (without session locks, and it must not block) when the
// active path is declared failing and no healthy path can take over: the session is about to be
// left without a working path. It is called once per episode; a path that recovers and fails
// again is reported again.
func (s *Session) SetOnPathFailing(f func(PathFailure)) {
	if f == nil {
		s.onFailing.Store(nil)
		return
	}
	s.onFailing.Store(&f)
}

// PathNote is one change of whether a path answers, for a journal.
type PathNote struct {
	SID  [16]byte
	Kind PathKind
	// Failing: the path was just declared not answering. Otherwise it answers again, After the declaration.
	Failing bool
	// Trigger is "no-pong" (a PING stayed without its PONG for Threshold) or "silence" (nothing came for
	// Threshold with data outstanding).
	Trigger                string
	Silent, Threshold, RTT time.Duration
	After                  time.Duration
}

// SetOnPathNote registers f, called without session locks for every such change; it must not block.
func (s *Session) SetOnPathNote(f func(PathNote)) {
	if f == nil {
		s.onNote.Store(nil)
		return
	}
	s.onNote.Store(&f)
}

// Healthy reports whether some path is neither failing nor dead.
func (s *Session) Healthy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.healthyPathLocked()
}
