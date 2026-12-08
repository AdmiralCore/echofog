package app

// The signals of a one-to-one call (services.md 4.3, CallSignal): the caller invites until the other
// side says it rings, and the called side rings only for a call that is fresh and from a mutual
// contact. What anybody else sends takes a place of its own and leaves little. The media of a call is
// joined by Calls.

import (
	"context"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/call"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// CallState is what happened to a call.
type CallState string

const (
	CallIncoming   CallState = "incoming"           // somebody calls: ring
	CallMissed     CallState = "missed"             // a call that did not or does not ring any more
	CallRinging    CallState = "ringing"            // the called side rings
	CallAccepted   CallState = "accepted"           // it answered
	CallDeclined   CallState = "declined"           // it refused
	CallUnanswered CallState = "unanswered"         // it did not answer in callTries
	CallElsewhere  CallState = "answered-elsewhere" // another device of the account answered or refused it: stop ringing
)

// CallEvent is one change of a call.
type CallEvent struct {
	State       CallState
	CallID      string
	Coordinator string   // the device ID of the media coordinator, hex
	Peer        [32]byte // the account node ID of the other side
	At          time.Time
}

const (
	// callEvery is how often an invitation is sent again, callTries how many go out in all: 45 s.
	callEvery = 3 * time.Second
	callTries = 15
	// ringFresh is how long ago, by the clock of the relay it lay on, an invitation may have been
	// stored and still ring.
	ringFresh = 60 * time.Second
	// ringFor is how long a call rings here at most: past it, it is a missed one, whether or not the cancel
	// of the caller ever came.
	ringFor = 60 * time.Second
	// strangerEvery is how often one account that is no contact is heard; maxStrangers bounds how many
	// are within that time.
	strangerEvery = time.Minute
	maxStrangers  = 64
	// whoNobody is the "who may call me" setting that silences everybody; whoEveryone is the only one
	// under which a call of a stranger leaves a missed call.
	whoNobody   = "nobody"
	whoEveryone = "everyone"
)

// The calls remembered are bounded apart: whoever fills one place pushes nothing out of another.
const (
	ownCalls     = iota // those this node makes
	contactCalls        // those of contacts
	otherCalls          // those of anybody else
	callPlaces
)

var maxCalls = [callPlaces]int{ownCalls: 64, contactCalls: 512, otherCalls: maxStrangers}

// ErrNoSuchCall reports an answer to a call that does not ring.
var ErrNoSuchCall = errors.New("app: no such call")

// RingConfig configures a Ring.
type RingConfig struct {
	// Send queues a call signal for an account.
	Send func(to [32]byte, c *chatpb.CallSignal) error
	// Coordinator is the device ID of this node in the call layer.
	Coordinator [32]byte
	Now         func() time.Time
	After       func(time.Duration) <-chan time.Time
	// RingAfter times how long a call rings here (nil: time.After).
	RingAfter func(time.Duration) <-chan time.Time
	// Mutual says whether the account is a contact of this node that has it as one too: only those
	// ring. Blocked accounts are not heard at all.
	Mutual, Blocked func(node [32]byte) bool
	// Known, when set, says why the account cannot be called (nil: it can): an invitation to an
	// account nobody added would go into the void.
	Known func(node [32]byte) error
	// ByLink says whether the account wrote by the public link and waits among the new ones.
	ByLink func(node [32]byte) bool
	// Chain, when set, builds the way to the account while the invitations go (a relayed path
	// through its anchor).
	Chain func(ctx context.Context, to [32]byte)
	// Answered, when set, is told that a ringing call was answered or refused on this device.
	Answered func(callID string)
	// Rang, when set, is told that an invitation of the caller started to ring here: the other devices of the account
	// may not have got it.
	Rang func(from [32]byte, callID, coordinator string, stored time.Time)
}

type ringCall struct {
	peer        [32]byte
	coordinator string
	out         bool
	place       int // ownCalls, contactCalls or otherCalls
	state       CallState
	stale       bool          // missed only because the invitation was old: a fresh one may still ring
	answered    chan struct{} // the other side rang: no more invitations
	end         context.CancelFunc
}

// mayRing says whether a call counted as missed may still ring: it was missed for its age alone.
func (c *ringCall) mayRing() bool { return c.stale }

// Ring keeps the calls of this node, both ways.
type Ring struct {
	cfg RingConfig

	mu    sync.Mutex
	who   func() string
	calls map[string]*ringCall
	order [callPlaces][]string
	// heard is when each stranger was heard last; strangers counts the invitations of strangers that
	// left nothing
	heard     map[[32]byte]time.Time
	strangers uint64
	subs      map[int]func(CallEvent)
	next      int
	// gone are calls another device answered before they got here, with when it was said
	gone map[string]time.Time
	wg   sync.WaitGroup
	done bool
}

// NewRing returns a Ring.
func NewRing(cfg RingConfig) *Ring {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.After == nil {
		cfg.After = time.After
	}
	if cfg.RingAfter == nil {
		cfg.RingAfter = time.After
	}
	return &Ring{cfg: cfg, calls: map[string]*ringCall{}, heard: map[[32]byte]time.Time{}, subs: map[int]func(CallEvent){}}
}

// SetWho gives the Ring the user's choice of who may call.
func (r *Ring) SetWho(f func() string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.who = f
}

// Subscribe calls cb for every change of a call until cancel is called.
func (r *Ring) Subscribe(cb func(CallEvent)) (cancel func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next++
	n := r.next
	r.subs[n] = cb
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.subs, n)
	}
}

func (r *Ring) emit(id string, c *ringCall, state CallState) {
	r.mu.Lock()
	e := CallEvent{State: state, CallID: id, Coordinator: c.coordinator, Peer: c.peer, At: r.cfg.Now()}
	subs := make([]func(CallEvent), 0, len(r.subs))
	for _, f := range r.subs {
		subs = append(subs, f)
	}
	r.mu.Unlock()
	for _, f := range subs {
		f(e)
	}
}

// addLocked remembers a call, forgetting the oldest one of its place when there are too many.
func (r *Ring) addLocked(id string, c *ringCall) {
	r.calls[id] = c
	order := append(r.order[c.place], id)
	if len(order) > maxCalls[c.place] {
		if old := r.calls[order[0]]; old != nil && old.end != nil {
			old.end()
		}
		delete(r.calls, order[0])
		order = order[1:]
	}
	r.order[c.place] = order
}

// Strangers is how many invitations of accounts that are no contacts were dropped without a trace.
func (r *Ring) Strangers() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.strangers
}

// hearLocked says whether a new call of an account that is no contact leaves a missed call: only when
// everyone may call, and once in strangerEvery. What does not is counted.
func (r *Ring) hearLocked(from [32]byte, who string) bool {
	now := r.cfg.Now()
	for n, at := range r.heard {
		if now.Sub(at) >= strangerEvery {
			delete(r.heard, n)
		}
	}
	if _, lately := r.heard[from]; who != whoEveryone || lately || len(r.heard) >= maxStrangers {
		r.strangers++
		return false
	}
	r.heard[from] = now
	return true
}

func (r *Ring) send(to [32]byte, id string, kind chatpb.CallKind) error {
	s := &chatpb.CallSignal{CallId: id, Kind: kind}
	if kind == chatpb.CallKind_CALL_KIND_INVITE || kind == chatpb.CallKind_CALL_KIND_ACCEPT {
		s.Coordinator = append([]byte(nil), r.cfg.Coordinator[:]...)
	}
	return r.cfg.Send(to, s)
}

// Start calls an account: it invites at once and again every callEvery until the other side rings,
// answers or refuses, and gives up after callTries. The caller coordinates the call.
func (r *Ring) Start(to [32]byte) (string, error) {
	if r.cfg.Known != nil {
		if err := r.cfg.Known(to); err != nil {
			return "", err
		}
	}
	id := call.NewInviteSecret()
	ctx, cancel := context.WithCancel(context.Background())
	c := &ringCall{peer: to, coordinator: hex.EncodeToString(r.cfg.Coordinator[:]), out: true, place: ownCalls,
		answered: make(chan struct{}), end: cancel}
	r.mu.Lock()
	if r.done {
		r.mu.Unlock()
		cancel()
		return "", ErrNoSuchCall
	}
	r.addLocked(id, c)
	r.mu.Unlock()
	if err := r.send(to, id, chatpb.CallKind_CALL_KIND_INVITE); err != nil {
		r.finish(id, c, "")
		return "", err
	}
	if r.cfg.Chain != nil {
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			r.cfg.Chain(ctx, to)
		}()
	}
	r.wg.Add(1)
	go r.invite(ctx, id, c)
	return id, nil
}

func (r *Ring) invite(ctx context.Context, id string, c *ringCall) {
	defer r.wg.Done()
	rang := false
	for n := 1; ; n++ {
		tick := r.cfg.After(callEvery)
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}
		if n >= callTries {
			break
		}
		select {
		case <-c.answered:
			rang = true
		default:
		}
		if !rang {
			_ = r.send(c.peer, id, chatpb.CallKind_CALL_KIND_INVITE)
		}
	}
	if r.finish(id, c, CallUnanswered) {
		_ = r.send(c.peer, id, chatpb.CallKind_CALL_KIND_CANCEL)
		r.emit(id, c, CallUnanswered)
	}
}

// finish ends a call that has not ended yet, and says whether it did.
func (r *Ring) finish(id string, c *ringCall, state CallState) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c.state == CallAccepted || c.state == CallDeclined || c.state == CallUnanswered || c.state == CallMissed || c.state == CallElsewhere {
		return false
	}
	if state == "" {
		state = CallMissed
	}
	c.state = state
	if c.end != nil {
		c.end()
	}
	return true
}

// HangUp takes back a call of ours that is not answered yet.
func (r *Ring) HangUp(id string) {
	r.mu.Lock()
	c := r.calls[id]
	r.mu.Unlock()
	if c != nil && c.out && r.finish(id, c, CallMissed) {
		_ = r.send(c.peer, id, chatpb.CallKind_CALL_KIND_CANCEL)
	}
}

// HangUpAll takes back every call of ours that is not answered yet.
func (r *Ring) HangUpAll() {
	r.mu.Lock()
	var ids []string
	for id, c := range r.calls {
		if c.out {
			ids = append(ids, id)
		}
	}
	r.mu.Unlock()
	for _, id := range ids {
		r.HangUp(id)
	}
}

// Accept answers a ringing call; the result is the device ID of its coordinator, to join it by.
func (r *Ring) Accept(id string) (string, error) {
	return r.answer(id, CallAccepted, chatpb.CallKind_CALL_KIND_ACCEPT)
}

// Decline refuses a ringing call.
func (r *Ring) Decline(id string) error {
	_, err := r.answer(id, CallDeclined, chatpb.CallKind_CALL_KIND_DECLINE)
	return err
}

func (r *Ring) answer(id string, state CallState, kind chatpb.CallKind) (string, error) {
	r.mu.Lock()
	c := r.calls[id]
	if c == nil || c.out || c.state != CallIncoming {
		r.mu.Unlock()
		return "", ErrNoSuchCall
	}
	c.state = state
	if c.end != nil {
		c.end() // the timer of the ring
	}
	r.mu.Unlock()
	if r.cfg.Answered != nil {
		r.cfg.Answered(id)
	}
	return c.coordinator, r.send(c.peer, id, kind)
}

// How long a call answered elsewhere is remembered before it got here, and how many.
const (
	goneFor = 2 * time.Minute
	maxGone = 64
)

// Forwarded rings for an invitation another device of this account got: the checks are those of one that came here,
// and it is passed no further.
func (r *Ring) Forwarded(from [32]byte, id, coordinator string, stored time.Time) {
	if r.cfg.Blocked != nil && r.cfg.Blocked(from) {
		return
	}
	r.invited(from, id, coordinator, stored)
}

// Elsewhere is told that another device of this account answered or refused the call: it stops ringing here, and one
// that is still on its way does not start.
func (r *Ring) Elsewhere(id string) {
	r.mu.Lock()
	c := r.calls[id]
	if c == nil {
		now := r.cfg.Now()
		for k, at := range r.gone {
			if now.Sub(at) >= goneFor || len(r.gone) >= maxGone {
				delete(r.gone, k)
			}
		}
		if r.gone == nil {
			r.gone = map[string]time.Time{}
		}
		r.gone[id] = now
		r.mu.Unlock()
		return
	}
	if c.out || c.state != CallIncoming && !(c.state == CallMissed && c.stale) {
		r.mu.Unlock()
		return
	}
	c.state, c.stale = CallElsewhere, false
	r.mu.Unlock()
	r.emit(id, c, CallElsewhere)
}

// Handle takes a call signal of an authenticated sender. stored is when it lay down on the relay it
// came from (or when it came over a session); zero when that is not known.
func (r *Ring) Handle(from [32]byte, s *chatpb.CallSignal, stored time.Time) {
	r.HandleFrom(from, [32]byte{}, s, stored)
}

// HandleFrom is Handle with the device the signal came from (zero: not known).
func (r *Ring) HandleFrom(from, device [32]byte, s *chatpb.CallSignal, stored time.Time) {
	if s == nil || r.cfg.Blocked != nil && r.cfg.Blocked(from) {
		return
	}
	id := s.GetCallId()
	switch s.GetKind() {
	case chatpb.CallKind_CALL_KIND_INVITE:
		coordinator := hex.EncodeToString(s.GetCoordinator())
		if r.invited(from, id, coordinator, stored) && r.cfg.Rang != nil {
			r.cfg.Rang(from, id, coordinator, stored)
		}
	case chatpb.CallKind_CALL_KIND_CANCEL:
		r.cancelled(from, id, s.GetAnsweredBy())
	default:
		r.replied(from, device, id, s.GetKind())
	}
}

// invited takes an invitation and says whether the call started to ring.
func (r *Ring) invited(from [32]byte, id, coordinator string, stored time.Time) bool {
	fresh := !stored.IsZero() && r.cfg.Now().Sub(stored) <= ringFresh
	mutual := r.cfg.Mutual != nil && r.cfg.Mutual(from)
	r.mu.Lock()
	ask := r.who
	r.mu.Unlock()
	who := ""
	if ask != nil {
		who = ask()
	}
	// one that waits among the new ones by link leaves a missed call unless nobody may call; it never rings
	if !mutual && who != whoNobody && r.cfg.ByLink != nil && r.cfg.ByLink(from) {
		who = whoEveryone
	}
	rings := fresh && mutual && who != whoNobody

	r.mu.Lock()
	c := r.calls[id]
	if at, answered := r.gone[id]; answered && c == nil && r.cfg.Now().Sub(at) < goneFor {
		r.addLocked(id, &ringCall{peer: from, coordinator: coordinator, place: contactCalls, state: CallElsewhere})
		delete(r.gone, id)
		r.mu.Unlock()
		return false
	}
	switch {
	case c == nil:
		c = &ringCall{peer: from, coordinator: coordinator, place: contactCalls}
		if !mutual {
			if !r.hearLocked(from, who) {
				r.mu.Unlock()
				return false
			}
			c.place = otherCalls
		}
		r.addLocked(id, c)
	case c.out || c.peer != from:
		r.mu.Unlock()
		return false
	case c.state == CallIncoming:
		r.mu.Unlock()
		return false // a repeat of the call that rings
	case c.state != CallMissed || !c.mayRing() || !rings:
		r.mu.Unlock()
		return false
	}
	state := CallMissed
	if rings {
		state = CallIncoming
	}
	c.state, c.stale = state, mutual && !fresh
	var replaced []string
	var old []*ringCall
	if rings {
		// one caller rings with one call at a time: the older one of the same account is missed
		for oid, o := range r.calls {
			if o != c && !o.out && o.peer == from && o.state == CallIncoming {
				o.state, o.stale = CallMissed, false
				if o.end != nil {
					o.end()
				}
				replaced, old = append(replaced, oid), append(old, o)
			}
		}
		r.ringForLocked(id, c)
	}
	r.mu.Unlock()
	for i, o := range old {
		r.emit(replaced[i], o, CallMissed)
	}
	if rings {
		_ = r.send(from, id, chatpb.CallKind_CALL_KIND_RINGING)
	}
	r.emit(id, c, state)
	return rings
}

// ringForLocked ends the ringing of a call after ringFor.
func (r *Ring) ringForLocked(id string, c *ringCall) {
	if r.done {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.end = cancel
	after := r.cfg.RingAfter
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer cancel()
		over := after(ringFor)
		select {
		case <-ctx.Done():
			return
		case <-over:
		}
		r.mu.Lock()
		if c.state != CallIncoming || ctx.Err() != nil {
			r.mu.Unlock()
			return
		}
		c.state, c.stale = CallMissed, false
		r.mu.Unlock()
		r.emit(id, c, CallMissed)
	}()
}

func (r *Ring) cancelled(from [32]byte, id string, answeredBy []byte) {
	if len(answeredBy) == 32 {
		r.taken(from, id, [32]byte(answeredBy))
		return
	}
	mutual := r.cfg.Mutual != nil && r.cfg.Mutual(from)
	r.mu.Lock()
	c := r.calls[id]
	switch {
	case c == nil && !mutual: // a stranger takes back a call nobody heard of
		r.mu.Unlock()
		return
	case c == nil: // the cancel got here first: the invitation will find the call over
		c = &ringCall{peer: from, place: contactCalls}
		r.addLocked(id, c)
	case c.out || c.peer != from || c.state != CallIncoming && !(c.state == CallMissed && c.stale):
		r.mu.Unlock()
		return
	}
	rang := c.state == CallIncoming || c.state == ""
	c.state, c.stale = CallMissed, false
	if c.end != nil {
		c.end()
	}
	r.mu.Unlock()
	if rang {
		r.emit(id, c, CallMissed)
	}
}

// taken is the caller saying that device by of this account answered or refused the call. By another device it stops
// ringing here, and a call this device answered too late is over; this device's own is left alone.
func (r *Ring) taken(from [32]byte, id string, by [32]byte) {
	if by == r.cfg.Coordinator {
		return
	}
	mutual := r.cfg.Mutual != nil && r.cfg.Mutual(from)
	r.mu.Lock()
	c := r.calls[id]
	switch {
	case c == nil && mutual: // it got here before the invitation, which finds the call over
		r.addLocked(id, &ringCall{peer: from, place: contactCalls, state: CallElsewhere})
		r.mu.Unlock()
		return
	case c == nil || c.out || c.peer != from || c.state != CallIncoming && c.state != CallAccepted && !(c.state == CallMissed && c.stale):
		r.mu.Unlock()
		return
	}
	c.state, c.stale = CallElsewhere, false
	if c.end != nil {
		c.end()
	}
	r.mu.Unlock()
	r.emit(id, c, CallElsewhere)
}

// replied takes what the called side says about a call of ours.
func (r *Ring) replied(from, device [32]byte, id string, kind chatpb.CallKind) {
	r.mu.Lock()
	c := r.calls[id]
	if c == nil || !c.out || c.peer != from || c.state != "" && c.state != CallRinging {
		r.mu.Unlock()
		return
	}
	var state CallState
	switch kind {
	case chatpb.CallKind_CALL_KIND_RINGING:
		if c.state == CallRinging {
			r.mu.Unlock()
			return
		}
		state = CallRinging
		close(c.answered)
	case chatpb.CallKind_CALL_KIND_ACCEPT:
		state = CallAccepted
	case chatpb.CallKind_CALL_KIND_DECLINE:
		state = CallDeclined
	default:
		r.mu.Unlock()
		return
	}
	c.state = state
	if state != CallRinging && c.end != nil {
		c.end()
	}
	r.mu.Unlock()
	if state != CallRinging && device != ([32]byte{}) {
		// the other devices of the called account ring on: they are told which one has the call
		_ = r.cfg.Send(c.peer, &chatpb.CallSignal{CallId: id, Kind: chatpb.CallKind_CALL_KIND_CANCEL, AnsweredBy: device[:]})
	}
	r.emit(id, c, state)
}

// Close ends the invitations that still go.
func (r *Ring) Close() {
	r.mu.Lock()
	r.done = true
	for _, c := range r.calls {
		if c.end != nil {
			c.end()
		}
	}
	r.mu.Unlock()
	r.wg.Wait()
}
