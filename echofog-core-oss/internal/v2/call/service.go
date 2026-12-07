package call

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	pb "github.com/echofog/echofog-core/internal/v2/call/pb"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/service"
)

const (
	// DefaultRequestTimeout is the timeout of a request-like signal (services.md 9.1).
	DefaultRequestTimeout = 2 * time.Second

	// MaxDatagramSignal is the largest SIGNAL wrapper this build duplicates on CALL_SIGNAL. A
	// datagram must fit the 1232-byte floor every path carries (wire.md 6.5); a larger lossy
	// signal still travels on the reliable stream.
	MaxDatagramSignal = 1200

	// DefaultMaxSignalsPerSecond bounds the signals accepted from one device before they are
	// parsed and verified: a busy room sends tens of them a second, while a flood would otherwise
	// spend a core on signatures. Zero in Config means this.
	DefaultMaxSignalsPerSecond = 2000

	// dedupeTTL and dedupeMax bound the memory of seen (sender, msg_id) pairs. The same signal
	// may arrive twice: on the stream and on CALL_SIGNAL.
	dedupeTTL = 30 * time.Second
	dedupeMax = 4096
)

// Peer is the authenticated peer of a call stream, in the types this package needs. The node
// adapts node.Peer to it.
type Peer struct {
	Node   [32]byte
	Device [32]byte
	SID    [16]byte
	Path   mux.PathKind
}

// Stream is the part of *mux.Stream the signalling service uses. The node passes a *mux.Stream;
// tests use an in-memory pipe.
type Stream interface {
	WriteFrame(typ uint64, flags byte, payload []byte) error
	ReadFrame() (frame.Frame, error)
	SetLimiter(frame.Limiter)
	Close() error
	CloseWithCode(code uint64, reason string) error
}

// Datagram is one CALL_SIGNAL datagram with the authenticated peer of its session.
type Datagram struct {
	Peer    Peer
	Type    uint64
	Payload []byte
}

// DatagramPort is the node's datagram view for the call service (registries.md 2).
type DatagramPort interface {
	Send(ctx context.Context, peer [32]byte, typ uint64, payload []byte) error
	Receive(ctx context.Context) (Datagram, error)
	Close() error
}

// Config wires one call/2 signalling service.
type Config struct {
	// Origin is the local device akey: the originator key of forwarded signals and the source of
	// the sender device ID. Required, Ed25519.
	Origin keys.AKey
	// Sign signs with the local device key. Required.
	Sign func([]byte) ([]byte, error)
	// Open opens (or reuses) a call/2 stream to a peer. Required for sending.
	Open func(ctx context.Context, device [32]byte) (Peer, Stream, error)
	// Datagrams carries the CALL_SIGNAL duplicates of lossy signals. Optional.
	Datagrams DatagramPort
	// Context ends the service; nil means Background.
	Context context.Context
	// Now is the corrected clock (AD13). Nil means time.Now.
	Now func() time.Time
	// After is the timer source of request timeouts (AD13). Nil means time.After.
	After func(time.Duration) <-chan time.Time
	// RequestTimeout is the timeout of one request-like signal. Zero means the 2 s default.
	RequestTimeout time.Duration
	// MaxSignalsPerSecond bounds the signals accepted from one device before parsing and
	// verification. Zero means DefaultMaxSignalsPerSecond.
	MaxSignalsPerSecond int
	// Rand returns message IDs; nil means math/rand/v2.
	Rand func() uint64
	// OnSignal receives every verified, non-duplicate signal. A signal that answers a Request
	// goes to the waiting Request instead. It runs on the stream's goroutine and must not block.
	OnSignal func(ctx context.Context, p Peer, m *pb.CallSignal, raw []byte)
	// Log receives diagnostics. Nil is silent.
	Log *slog.Logger
}

// Service serves and drives call/2 signalling.
type Service struct {
	cfg    Config
	ctx    context.Context
	cancel context.CancelFunc
	req    atomic.Uint64

	mu     sync.Mutex
	links  map[[32]byte]*link
	closed bool

	seenMu    sync.Mutex
	seen      map[dedupeKey]time.Time
	seenOrder []dedupeEntry // insertion order: the oldest first

	rateMu sync.Mutex
	rate   map[[32]byte]*signalBucket

	rateLimited atomic.Uint64
	selfSignals atomic.Uint64
}

// signalBucket is a token bucket of the signals accepted from one device.
type signalBucket struct {
	tokens float64
	at     time.Time
}

// maxSignalSources bounds the per-device buckets kept.
const maxSignalSources = 1024

type dedupeEntry struct {
	key dedupeKey
	at  time.Time
}

type dedupeKey struct {
	sender [32]byte
	msgID  uint64
}

type link struct {
	device [32]byte

	mu      sync.Mutex
	peer    Peer
	stream  Stream
	pending map[uint64]chan *pb.CallSignal

	openMu sync.Mutex

	// what was sent lately, and the stream it last went into: said again on the next stream
	sent   []sentSignal
	sentOn Stream
}

type sentSignal struct {
	raw []byte
	at  time.Time
}

// A path that stopped carrying is noticed in a few seconds: what was sent that long ago is sent again on
// the next one. The receiver drops what it already has by msg_id.
const (
	resendWindow = 5 * time.Second
	resendMax    = 128
)

// stranded: the stream stays on a path the session left (mux.Stream.Stranded).
func stranded(st Stream) bool {
	s, ok := st.(interface{ Stranded() bool })
	return ok && s.Stranded()
}

func (l *link) remember(raw []byte, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for len(l.sent) > 0 && (len(l.sent) >= resendMax || now.Sub(l.sent[0].at) > resendWindow) {
		l.sent = l.sent[1:]
	}
	l.sent = append(l.sent, sentSignal{raw, now})
}

// owed is what goes into st before the signal at hand: nothing, unless the stream changed. The one used
// before may have lost its path without this side knowing yet (the peer opens the next one as well).
func (l *link) owed(st Stream) [][]byte {
	l.mu.Lock()
	prev := l.sentOn
	l.sentOn = st
	var out [][]byte
	for _, s := range l.sent[:max(0, len(l.sent)-1)] {
		out = append(out, s.raw)
	}
	l.mu.Unlock()
	if prev == nil || prev == st {
		return nil
	}
	return out
}

// ServiceStats counts what the service refused before it parsed it, and the signals that came
// back as its own. A refusal reason is kept here, so a dropped path report is not a silent loss.
type ServiceStats struct {
	SignalsRateLimited uint64
	SignalsSelf        uint64
}

// Stats returns the counters.
func (s *Service) Stats() ServiceStats {
	return ServiceStats{
		SignalsRateLimited: s.rateLimited.Load(),
		SignalsSelf:        s.selfSignals.Load(),
	}
}

// admitSignal takes one token from the device's budget. The bucket is bounded, and a bucket of a
// device that went quiet is forgotten rather than shared.
func (s *Service) admitSignal(device [32]byte) bool {
	limit := float64(s.cfg.MaxSignalsPerSecond)
	if limit <= 0 {
		limit = DefaultMaxSignalsPerSecond
	}
	at := s.cfg.Now()
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	b := s.rate[device]
	if b == nil {
		if len(s.rate) >= maxSignalSources {
			var oldest [32]byte
			var oldestAt time.Time
			first := true
			for d, x := range s.rate {
				if first || x.at.Before(oldestAt) {
					oldest, oldestAt, first = d, x.at, false
				}
			}
			delete(s.rate, oldest)
		}
		b = &signalBucket{tokens: limit, at: at}
		s.rate[device] = b
	}
	if el := at.Sub(b.at); el > 0 {
		b.tokens = min(limit, b.tokens+limit*el.Seconds())
		b.at = at
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// New returns a call signalling service.
func New(cfg Config) (*Service, error) {
	if len(cfg.Origin) == 0 {
		return nil, fmt.Errorf("%w: no origin key", ErrBadSignature)
	}
	if _, err := keys.ParseKind(cfg.Origin, keys.Ed25519); err != nil {
		return nil, fmt.Errorf("%w: origin: %v", ErrBadSignature, err)
	}
	if err := keys.CheckEd25519Public(cfg.Origin.Key()); err != nil {
		return nil, fmt.Errorf("%w: origin: %v", ErrBadSignature, err)
	}
	if cfg.Sign == nil {
		return nil, ErrNoSigner
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.After == nil {
		cfg.After = time.After
	}
	if cfg.Rand == nil {
		cfg.Rand = rand.Uint64
	}
	if cfg.RequestTimeout == 0 {
		cfg.RequestTimeout = DefaultRequestTimeout
	}
	parent := cfg.Context
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	return &Service{
		cfg:    cfg,
		ctx:    ctx,
		cancel: cancel,
		links:  map[[32]byte]*link{},
		seen:   map[dedupeKey]time.Time{},
		rate:   map[[32]byte]*signalBucket{},
	}, nil
}

// Handle serves one incoming call/2 stream. It owns the stream and ends it.
func (s *Service) Handle(ctx context.Context, p Peer, st Stream) {
	s.serve(ctx, p, st)
}

func (s *Service) serve(ctx context.Context, p Peer, st Stream) {
	if spec, ok := service.Builtin(service.Call); ok {
		st.SetLimiter(spec.Versions[Version].Limiter())
	}
	l := s.link(p.Device)
	l.attach(p, st)
	defer func() {
		l.detach(st)
		_ = st.Close()
	}()

	for {
		f, err := st.ReadFrame()
		if err != nil {
			return
		}
		if f.Type != TypeSignal {
			_ = st.CloseWithCode(frame.CodeProtocolViolation, "")
			return
		}
		err = s.Process(ctx, p, f.Payload)
		switch {
		case err == nil, errors.Is(err, ErrDuplicate),
			errors.Is(err, ErrBadSignature), errors.Is(err, ErrMissingSignature),
			errors.Is(err, ErrUnexpectedSignature), errors.Is(err, ErrSpoofedSender),
			errors.Is(err, ErrUnknownAction), errors.Is(err, ErrBadJoin):
			// A forged or unusable signal is dropped; the stream stays usable.
		default:
			if errors.Is(err, ErrMalformed) {
				_ = st.CloseWithCode(frame.CodeProtocolViolation, "")
				return
			}
		}
	}
}

// Process verifies one SIGNAL wrapper and delivers it. It is used by the stream handler and by
// the CALL_SIGNAL datagram loop; a bad signature, a wrong sender, an unknown action and a
// duplicate are dropped with an error, never delivered. The per-device budget is taken first, so a
// flood costs no parsing and no signature checks.
func (s *Service) Process(ctx context.Context, p Peer, raw []byte) error {
	// A datagram of our own device that came back on a loop is not a foreign peer: it is counted
	// apart and spends no budget of another device.
	if p.Device == s.cfg.Origin.ID() {
		s.selfSignals.Add(1)
	} else if !s.admitSignal(p.Device) {
		s.rateLimited.Add(1)
		return ErrRateLimited
	}
	sig, err := Parse(raw)
	if err != nil {
		return err
	}
	if sig.Msg.MsgId == 0 {
		// services.md 9.1: msg_id 0 is invalid, dropped and not deduplicated. The replay window never
		// records it, so a copy of such a signal could be played back at will.
		return ErrMalformed
	}
	if err := sig.Verify(p.Device); err != nil {
		return err
	}
	if s.duplicate(sig.Msg.Sender, sig.Msg.MsgId) {
		return ErrDuplicate
	}
	if sig.Msg.Req != 0 {
		l := s.link(p.Device)
		l.mu.Lock()
		ch := l.pending[sig.Msg.Req]
		delete(l.pending, sig.Msg.Req)
		l.mu.Unlock()
		if ch != nil {
			select {
			case ch <- sig.Msg:
			default:
			}
			return nil
		}
	}
	if s.cfg.OnSignal != nil {
		s.cfg.OnSignal(ctx, p, sig.Msg, raw)
	}
	return nil
}

// Send signs a forwarded signal (or leaves a hop-local one unsigned), fills the sender, message
// id and timestamp, and writes it. A lossy signal (NACK, reports) is also duplicated on a
// CALL_SIGNAL datagram when it fits.
func (s *Service) Send(ctx context.Context, p Peer, m *pb.CallSignal) error {
	if m == nil {
		return fmt.Errorf("%w: nil signal", ErrMalformed)
	}
	self := s.cfg.Origin.ID()
	m.Sender = self[:]
	if m.MsgId == 0 {
		m.MsgId = s.cfg.Rand()
		if m.MsgId == 0 {
			m.MsgId = 1
		}
	}
	// This is a self-originated signal: it carries the corrected clock (AD13), never the device's
	// raw one. A receiver's JoinGuard grades freshness by the corrected clock; a raw timestamp
	// minutes off looked stale and its join was refused.
	m.Timestamp = s.cfg.Now().UnixMilli()
	var origin keys.AKey
	var sign func([]byte) ([]byte, error)
	if IsForwarded(m.Action) {
		origin, sign = s.cfg.Origin, s.cfg.Sign
	}
	raw, err := Encode(m, origin, sign)
	if err != nil {
		return err
	}
	return s.sendRaw(ctx, p, raw, m.Action)
}

// Forward writes a received wrapper unchanged: a relay never re-encodes the signed bytes.
func (s *Service) Forward(ctx context.Context, p Peer, raw []byte) error {
	return s.sendStream(ctx, p, raw)
}

// Request sends a request-like signal and waits for its answer, which echoes Req. A request
// that gets no answer in RequestTimeout is abandoned; the stream stays usable (services.md 9.1).
func (s *Service) Request(ctx context.Context, p Peer, m *pb.CallSignal) (*pb.CallSignal, error) {
	if m == nil {
		return nil, fmt.Errorf("%w: nil signal", ErrMalformed)
	}
	req := s.req.Add(1)
	if req == 0 {
		req = s.req.Add(1)
	}
	m.Req = req
	l := s.link(p.Device)
	ch := make(chan *pb.CallSignal, 1)
	l.mu.Lock()
	if l.pending == nil {
		l.pending = map[uint64]chan *pb.CallSignal{}
	}
	l.pending[req] = ch
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		if l.pending[req] == ch {
			delete(l.pending, req)
		}
		l.mu.Unlock()
	}()

	if err := s.Send(ctx, p, m); err != nil {
		return nil, err
	}
	select {
	case answer := <-ch:
		return answer, nil
	case <-s.cfg.After(s.cfg.RequestTimeout):
		return nil, ErrTimeout
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.ctx.Done():
		return nil, ErrClosed
	}
}

func (s *Service) sendRaw(ctx context.Context, p Peer, raw []byte, action Action) error {
	streamErr := s.sendStream(ctx, p, raw)
	lossy := IsLossy(action) && s.cfg.Datagrams != nil && len(raw) <= MaxDatagramSignal
	if !lossy {
		return streamErr
	}
	dgErr := s.cfg.Datagrams.Send(ctx, p.Device, frame.DgramCallSignal, raw)
	if streamErr != nil && dgErr != nil {
		return streamErr
	}
	return nil
}

func (s *Service) sendStream(ctx context.Context, p Peer, raw []byte) error {
	if s.isClosed() {
		return ErrClosed
	}
	l := s.link(p.Device)
	l.remember(raw, s.cfg.Now())
	l.mu.Lock()
	old := l.stream
	l.mu.Unlock()
	if old != nil && stranded(old) {
		l.detach(old)
		go func() { _ = old.Close() }() // its path may not take even this
	}
	st, err := s.streamFor(ctx, p.Device)
	if err != nil {
		return err
	}
	for _, again := range l.owed(st) {
		if err := st.WriteFrame(TypeSignal, 0, again); err != nil {
			return err
		}
	}
	return st.WriteFrame(TypeSignal, 0, raw)
}

func (s *Service) streamFor(ctx context.Context, device [32]byte) (Stream, error) {
	l := s.link(device)
	l.mu.Lock()
	st := l.stream
	l.mu.Unlock()
	if st != nil {
		return st, nil
	}
	l.openMu.Lock()
	defer l.openMu.Unlock()
	l.mu.Lock()
	st = l.stream
	l.mu.Unlock()
	if st != nil {
		return st, nil
	}
	if s.cfg.Open == nil {
		return nil, ErrNoTransport
	}
	p, st, err := s.cfg.Open(ctx, device)
	if err != nil {
		return nil, err
	}
	l.attach(p, st)
	go s.serve(s.ctx, p, st)
	return st, nil
}

// ReceiveDatagrams delivers CALL_SIGNAL datagrams until the port or ctx ends. Malformed and
// forged datagrams are dropped silently: a datagram is never answered with an error.
func (s *Service) ReceiveDatagrams(ctx context.Context) error {
	if s.cfg.Datagrams == nil {
		return ErrNoDatagrams
	}
	for {
		d, err := s.cfg.Datagrams.Receive(ctx)
		if err != nil {
			return err
		}
		if d.Type != frame.DgramCallSignal {
			continue
		}
		_ = s.Process(ctx, d.Peer, d.Payload)
	}
}

// Close stops the service, closes its streams and the datagram port.
func (s *Service) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	links := make([]*link, 0, len(s.links))
	for _, l := range s.links {
		links = append(links, l)
	}
	s.mu.Unlock()

	s.cancel()
	for _, l := range links {
		l.mu.Lock()
		st := l.stream
		l.stream = nil
		l.mu.Unlock()
		if st != nil {
			_ = st.Close()
		}
	}
	if s.cfg.Datagrams != nil {
		return s.cfg.Datagrams.Close()
	}
	return nil
}

func (s *Service) link(device [32]byte) *link {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.links[device]
	if l == nil {
		l = &link{device: device, pending: map[uint64]chan *pb.CallSignal{}}
		s.links[device] = l
	}
	return l
}

func (s *Service) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (l *link) attach(p Peer, st Stream) {
	l.mu.Lock()
	l.peer = p
	l.stream = st
	l.mu.Unlock()
}

func (l *link) detach(st Stream) {
	l.mu.Lock()
	if l.stream == st {
		l.stream = nil
	}
	l.mu.Unlock()
}

func (s *Service) duplicate(sender []byte, msgID uint64) bool {
	if msgID == 0 || len(sender) != 32 {
		return false
	}
	var k dedupeKey
	copy(k.sender[:], sender)
	k.msgID = msgID
	now := s.cfg.Now()
	s.seenMu.Lock()
	defer s.seenMu.Unlock()
	if t, ok := s.seen[k]; ok && now.Sub(t) < dedupeTTL {
		return true
	}
	// Make room by dropping the oldest entries only: forgetting everything would let a peer that
	// fills the table replay signals it saw just before (T9.1 finding 2).
	for len(s.seenOrder) > 0 && (len(s.seen) >= dedupeMax || now.Sub(s.seenOrder[0].at) >= dedupeTTL) {
		e := s.seenOrder[0]
		s.seenOrder = s.seenOrder[1:]
		if s.seen[e.key] == e.at {
			delete(s.seen, e.key)
		}
	}
	s.seen[k] = now
	s.seenOrder = append(s.seenOrder, dedupeEntry{key: k, at: now})
	return false
}

// SenderID is the device ID of the local origin key.
func (s *Service) SenderID() [32]byte { return s.cfg.Origin.ID() }
