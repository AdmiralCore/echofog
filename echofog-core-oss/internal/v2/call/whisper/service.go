package whisper

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/call/route"
)

// Errors of a press.
var (
	ErrBusy      = errors.New("whisper: a whisper is already going on")
	ErrNoSession = errors.New("whisper: cannot whisper now (no session the route allows)")
	ErrNotSeated = errors.New("whisper: the target is not seated in the call")
	ErrLimit     = errors.New("whisper: too soon or too long")
	ErrTarget    = errors.New("whisper: not a valid target")
)

const (
	linkWait       = 3 * time.Second
	offerCopies    = 3
	offerGap       = 100 * time.Millisecond
	firstUnitAfter = 60 * time.Millisecond
	heldFrames     = 3
	seatCheckEvery = time.Second
)

// Net sends a whisper datagram on the path kind call_route allows (callnet.Transport.SendWhisper).
type Net interface {
	SendWhisper(to [32]byte, payload []byte) error
}

// Linker makes sure there is a session the route allows, or says there cannot be one now.
type Linker interface {
	Ensure(ctx context.Context, to [32]byte) error
}

// Gate is what the call layer does while a whisper is active: it keeps the room's microphone and its
// speaking indicator silent (vwhisper.md §7.1).
type Gate interface {
	SetWhispering(active bool)
}

// ServiceConfig wires a Service.
type ServiceConfig struct {
	Net    Net
	Link   Linker
	Gate   Gate
	CallID func() string
	Self   [32]byte
	Epoch  func() uint64
	Now    func() time.Time
	// Seated tells whether the target is still seated in the newest manifest.
	Seated func(peer [32]byte) bool
}

type going struct {
	s        *Sender
	target   [32]byte
	started  time.Time
	offers   int
	held     [][]byte
	flushed  bool
	lastSeat time.Time
}

// Service is the whisperer's side: one whisper at a time. It owns the gate: the room's microphone is
// silent exactly from the moment Press returns until the end marker has gone out.
type Service struct {
	cfg ServiceConfig

	mu     sync.Mutex
	gateMu sync.Mutex // orders the gate calls: the gate always ends up as the state says (see syncGate)
	cur    *going
	starts []time.Time // starts of the last 10 minutes
	spent  []time.Duration
}

// NewService returns a service.
func NewService(cfg ServiceConfig) *Service { return &Service{cfg: cfg} }

func (s *Service) now() time.Time {
	if s.cfg.Now != nil {
		return s.cfg.Now()
	}
	return time.Now()
}

// Press starts a whisper to target (whose announced whisper key is targetWK). The room's microphone is
// gated before it returns; when it cannot start, nothing was sent and the microphone was not touched.
func (s *Service) Press(ctx context.Context, target [32]byte, targetWK []byte) error {
	s.mu.Lock()
	if s.cur != nil {
		s.mu.Unlock()
		return ErrBusy
	}
	s.mu.Unlock()
	if target == s.cfg.Self || len(targetWK) != 32 {
		return ErrTarget
	}
	if s.cfg.Seated != nil && !s.cfg.Seated(target) {
		return ErrNotSeated
	}
	now := s.now()
	s.mu.Lock()
	if s.tooSoon(now) {
		s.mu.Unlock()
		return ErrLimit
	}
	s.mu.Unlock()
	lctx, cancel := context.WithTimeout(ctx, linkWait)
	defer cancel()
	if s.cfg.Link == nil {
		return ErrNoSession
	}
	if err := s.cfg.Link.Ensure(lctx, target); err != nil {
		if errors.Is(err, ErrNoSession) {
			return err
		}
		return fmt.Errorf("%w: %v", ErrNoSession, err)
	}
	var epoch uint64
	if s.cfg.Epoch != nil {
		epoch = s.cfg.Epoch()
	}
	callID := ""
	if s.cfg.CallID != nil {
		callID = s.cfg.CallID()
	}
	snd, err := NewSender(Params{CallID: callID, Whisperer: s.cfg.Self, Target: target, TargetWK: targetWK, Epoch: epoch, Now: now})
	if err != nil {
		return fmt.Errorf("%w: %v", ErrTarget, err)
	}
	s.mu.Lock()
	if s.cur != nil { // lost a race with another press
		s.mu.Unlock()
		snd.Wipe()
		return ErrBusy
	}
	s.cur = &going{s: snd, target: target, started: now, offers: 1, lastSeat: now}
	s.starts = append(s.starts, now)
	s.mu.Unlock()
	// the gate first: the room hears silence before anything else is done
	s.syncGate()
	if err := s.cfg.Net.SendWhisper(target, snd.Offer()); err != nil {
		s.finish(now, false)
		return err
	}
	return nil
}

func (s *Service) tooSoon(now time.Time) bool {
	var played time.Duration
	keep := s.starts[:0]
	var last time.Time
	for _, t := range s.starts {
		if now.Sub(t) <= budgetWindow {
			keep = append(keep, t)
			if t.After(last) {
				last = t
			}
		}
	}
	s.starts = keep
	for _, d := range s.spent {
		played += d
	}
	if !last.IsZero() && now.Sub(last) < startEvery {
		return true
	}
	return played >= budgetMax
}

// Frame takes one Opus frame of the whisper microphone branch.
func (s *Service) Frame(opus []byte) {
	if len(opus) > MaxOpus {
		return
	}
	now := s.now()
	s.mu.Lock()
	c := s.cur
	if c == nil {
		s.mu.Unlock()
		return
	}
	if !c.flushed && now.Sub(c.started) < firstUnitAfter {
		if len(c.held) >= heldFrames {
			c.held = c.held[1:]
		}
		c.held = append(c.held, append([]byte(nil), opus...))
		s.mu.Unlock()
		return
	}
	held := c.held
	c.held, c.flushed = nil, true
	snd, target := c.s, c.target
	s.mu.Unlock()
	failed := false
	for _, f := range append(held, opus) {
		u, err := snd.Frame(f)
		if err != nil {
			continue
		}
		if err := s.cfg.Net.SendWhisper(target, u); errors.Is(err, route.ErrNoPath) {
			failed = true
		}
	}
	if failed {
		s.finish(now, true)
	}
}

// Release ends the whisper: the end marker goes out, then the room's microphone returns.
func (s *Service) Release() { s.finish(s.now(), true) }

func (s *Service) finish(now time.Time, sendEnd bool) {
	s.mu.Lock()
	c := s.cur
	s.cur = nil
	if c != nil {
		s.spent = append(s.spent, now.Sub(c.started))
		if len(s.spent) > 64 {
			s.spent = s.spent[len(s.spent)-64:]
		}
	}
	s.mu.Unlock()
	if c == nil {
		return
	}
	if sendEnd {
		for i := 0; i < 2; i++ { // the end marker is repeated: a datagram can be lost
			if end := c.s.End(); end != nil {
				_ = s.cfg.Net.SendWhisper(c.target, end)
			}
		}
	}
	c.s.Wipe()
	s.syncGate()
}

// syncGate makes the room's microphone gate match the state: on exactly while a whisper is going on. It is
// the only place that calls the gate, and it reads the state under the gate's own lock, so a press that begins
// while an earlier whisper is still finishing can never be undone by the finish: whatever order the two run in,
// the last call sees the newest state.
func (s *Service) syncGate() {
	if s.cfg.Gate == nil {
		return
	}
	s.gateMu.Lock()
	defer s.gateMu.Unlock()
	s.mu.Lock()
	on := s.cur != nil
	s.mu.Unlock()
	s.cfg.Gate.SetWhispering(on)
}

// Tick drives the offer repeats, the flush of the held frames, the 60 s limit and the seat check.
func (s *Service) Tick() {
	now := s.now()
	s.mu.Lock()
	c := s.cur
	if c == nil {
		s.mu.Unlock()
		return
	}
	if now.Sub(c.started) >= MaxDuration {
		s.mu.Unlock()
		s.finish(now, true)
		return
	}
	seatDue := now.Sub(c.lastSeat) >= seatCheckEvery
	if seatDue {
		c.lastSeat = now
	}
	var out [][]byte
	for c.offers < offerCopies && now.Sub(c.started) >= time.Duration(c.offers)*offerGap {
		out = append(out, c.s.Offer())
		c.offers++
	}
	if !c.flushed && now.Sub(c.started) >= firstUnitAfter {
		for _, f := range c.held {
			if u, err := c.s.Frame(f); err == nil {
				out = append(out, u)
			}
		}
		c.held, c.flushed = nil, true
	}
	target := c.target
	s.mu.Unlock()
	if seatDue && s.cfg.Seated != nil && !s.cfg.Seated(target) {
		s.finish(now, true)
		return
	}
	for _, p := range out {
		if err := s.cfg.Net.SendWhisper(target, p); errors.Is(err, route.ErrNoPath) {
			s.finish(now, false)
			return
		}
	}
}

// Active tells whether a whisper is going on.
func (s *Service) Active() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur != nil
}

// Policy is what decides whether a whisper may open a new session (vwhisper.md §5.1).
type Policy struct {
	Route     route.Route
	Proxy     bool
	Anonymous bool
}

// MayOpen: a new session is opened for a whisper only in auto/direct, with no proxy and no anonymous mode.
func (p Policy) MayOpen() bool {
	return p.Route != route.Relay && !p.Proxy && !p.Anonymous
}

// Usable tells whether a live session has a path kind the route allows.
func Usable(r route.Route, l route.Link) bool {
	if l == nil {
		return false
	}
	_, err := route.Choose(r, route.Kinds(l, r))
	return err == nil
}

// PolicyLinker implements Linker over the call layer's own link facility.
type PolicyLinker struct {
	Links  func(to [32]byte) (route.Link, bool)
	Route  func() route.Route
	Policy func() Policy
	Dial   func(ctx context.Context, to [32]byte) error
}

func (l PolicyLinker) usable(to [32]byte) bool {
	if l.Links == nil {
		return false
	}
	lk, ok := l.Links(to)
	r := route.Auto
	if l.Route != nil {
		r = l.Route()
	}
	return ok && Usable(r, lk)
}

// Ensure returns nil when a usable session exists or one could be opened where the policy allows.
func (l PolicyLinker) Ensure(ctx context.Context, to [32]byte) error {
	if l.usable(to) {
		return nil
	}
	if l.Policy == nil || !l.Policy().MayOpen() || l.Dial == nil {
		return ErrNoSession
	}
	if err := l.Dial(ctx, to); err != nil {
		return fmt.Errorf("%w: %v", ErrNoSession, err)
	}
	if l.usable(to) {
		return nil
	}
	return ErrNoSession
}
