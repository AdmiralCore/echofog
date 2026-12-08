package app

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/door"
	"github.com/echofog/echofog-core/internal/v2/call/dice"
)

// The registry of the ephemeral events of a call (CALL-EVENTS-1, docs/protocol/v2/call-events.md).
//
// An ephemeral event is about the call that is going on: a throw at the speaker, and later a drawing
// over a stream, a running comment, a die. It rides in the call announcement (callWire), is never
// written to the conversation log, and is judged by the node that receives it. Every type is one entry
// of the registry; a new type adds an entry, a decoder and tests, and no other branch to the node.

// eventWho says who may send a type.
type eventWho int

const (
	// whoMember: anyone who announced itself in the call.
	whoMember eventWho = iota
	// whoHost: who started the call, or a moderator of the room.
	whoHost
	// whoModerator: a moderator of the room.
	whoModerator
)

// callPayload is what a decoder read from a message. Throw and Target are the members of the throw;
// a type with more reads them from Raw (the "e" member), which is bounded by the size of the type.
type callPayload struct {
	Throw, Target string
	Raw           json.RawMessage
	Scrawl        *ScrawlSeg
	Danmaku       *DanmakuMsg
	Dice          *dice.Event
}

// eventType is one entry of the registry.
type eventType struct {
	// Kind is the value of "k" on the wire.
	Kind string
	// Screen is the kind of the group event the node gives its screen when it accepts one.
	Screen string
	// Size is the largest message (the whole metadata) the type accepts, at most maxCallWire.
	Size int
	// Burst events per Window are the rate of one sender in one room, counted by the receiver.
	Burst  int
	Window time.Duration
	// Who may send it.
	Who eventWho
	// Switch is the room switch that turns the type off ("" none).
	Switch string
	// NeverJournal MUST be set: an ephemeral event is never written to the conversation log. It is a
	// declaration the registry checks, not a switch.
	NeverJournal bool
	// OffErr and FastErr are what a sender is told when the room has the type off and when it is too
	// fast; nil gives the generic ones.
	OffErr, FastErr error
	// Decode reads and checks the payload of a message; false drops it.
	Decode func(w *callWire) (callPayload, bool)
	// Fill puts the payload into the event for the screen.
	Fill func(ev *GroupEvent, p callPayload)
	// Stateful, when set, is a type with state (dice.md): after the checks of call-events.md section 3.1 the
	// node hands the payload to it instead of drawing it at once. It returns the events for the screen and what
	// to run after the lock is released. Call with a.gc.mu held.
	Stateful func(a *App, p callPayload, w *callWire, key, fromHex string, g *gcall, now time.Time) ([]GroupEvent, []func())
}

var (
	// ErrEventOff reports an event of a type the room has turned off.
	ErrEventOff = errors.New("app: this kind of event is off in this room")
	// ErrEventTooFast reports events of one sender faster than the rate of their type.
	ErrEventTooFast = errors.New("app: too many events")
	// ErrScrawlsOff and ErrCommentsOff report the room has turned scrawls, or running comments, off.
	ErrScrawlsOff  = errors.New("app: scrawls are off in this room")
	ErrCommentsOff = errors.New("app: running comments are off in this room")
)

// eventRegistry is the call event types an App knows, by kind, and the names of the room switches.
type eventRegistry struct {
	types    map[string]*eventType
	switches map[string]bool
}

// newEventRegistry is a registry of the built-in types.
func newEventRegistry() *eventRegistry {
	// the whisper has no event type of its own, only a switch of the room
	r := &eventRegistry{types: map[string]*eventType{}, switches: map[string]bool{"whisper": true}}
	registerThrow(r)
	registerClip(r)
	registerDice(r)
	registerScrawls(r)
	registerSnap(r)
	registerStage(r)
	return r
}

// registry is the one of this App, made at first use.
func (a *App) registry() *eventRegistry {
	a.eventsOnce.Do(func() { a.events = newEventRegistry() })
	return a.events
}

// maxEventCounters bounds the rate counters a node keeps (call-events.md §3.2); maxSwitchNames bounds
// the names one message may set.
const (
	maxEventCounters = 4096
	maxSwitchNames   = 16
)

func (r *eventRegistry) register(et eventType) {
	if et.Kind == "" || r.types[et.Kind] != nil || et.Decode == nil || et.Fill == nil {
		panic("app: a call event type must have a new kind, a decoder and a screen filler: " + et.Kind)
	}
	if !et.NeverJournal {
		panic("app: call event " + et.Kind + " is not declared never in the log")
	}
	if et.Size <= 0 || et.Size > maxCallWire || et.Burst < 1 || et.Window <= 0 {
		panic("app: call event " + et.Kind + " has no size or rate")
	}
	switch et.Kind {
	case "call", "alive", "end", "leave", "tcfg", "rcfg":
		panic("app: call event " + et.Kind + " is a lifecycle kind")
	}
	cp := et
	r.types[et.Kind] = &cp
	if et.Switch != "" {
		r.switches[et.Switch] = true
	}
}

// knownSwitch says whether name is a room switch of the registry.
func (r *eventRegistry) knownSwitch(name string) bool { return r.switches[name] }

func (et *eventType) offErr() error {
	if et.OffErr != nil {
		return et.OffErr
	}
	return ErrEventOff
}

func (et *eventType) fastErr() error {
	if et.FastErr != nil {
		return et.FastErr
	}
	return ErrEventTooFast
}

// registerThrow adds the types of the throw.
func registerThrow(r *eventRegistry) {
	r.register(eventType{
		Kind: "throw", Screen: "callthrow", Size: maxCallWire, Burst: 1, Window: 3 * time.Second,
		Who: whoMember, Switch: "throw", NeverJournal: true, OffErr: ErrThrowsOff, FastErr: ErrThrowTooFast,
		Decode: func(w *callWire) (callPayload, bool) {
			if len(w.Th) > 32 || !validThrowKind(w.Th) || w.P == "" || !callPeerHex(w.P) {
				return callPayload{}, false
			}
			return callPayload{Throw: w.Th, Target: w.P}, true
		},
		Fill: func(ev *GroupEvent, p callPayload) { ev.Throw, ev.Target = p.Throw, p.Target },
	})
}

// ---- the rate -----------------------------------------------------------------------------------------------

// eventLimiter counts the events of each key (a room, a type and a sender) at the receiver: at most
// burst per window. It holds a bounded number of counters.
type eventLimiter struct {
	m map[string][]time.Time
}

func newEventLimiter() *eventLimiter { return &eventLimiter{m: map[string][]time.Time{}} }

// stillCounted keeps the times of a counter that are inside their window. An event stamped in the
// future (the clock went back) does not count.
func stillCounted(ts []time.Time, window time.Duration, now time.Time) []time.Time {
	out := ts[:0]
	for _, t := range ts {
		if !now.Before(t) && now.Sub(t) < window {
			out = append(out, t)
		}
	}
	return out
}

// admit reports whether one more event of key is within the rate, and counts it if it is.
func (l *eventLimiter) admit(key string, burst int, window time.Duration, now time.Time) bool {
	if l.m == nil {
		l.m = map[string][]time.Time{}
	}
	ts, known := l.m[key]
	ts = stillCounted(ts, window, now)
	if len(ts) >= burst {
		l.m[key] = ts
		return false
	}
	if !known && len(l.m) >= maxEventCounters {
		for k, v := range l.m { // counters whose window has passed make room
			if len(stillCounted(v, window, now)) == 0 {
				delete(l.m, k)
			}
		}
		if len(l.m) >= maxEventCounters {
			return false // every counter is alive: the event that needs a new one is dropped
		}
	}
	l.m[key] = append(ts, now)
	return true
}

func (l *eventLimiter) size() int { return len(l.m) }

// rate is the receiver's counters of the events of the registry. Call with mu held.
func (b *callBook) rate() *eventLimiter {
	if b.limit == nil {
		b.limit = newEventLimiter()
	}
	return b.limit
}

// ---- the room switches --------------------------------------------------------------------------------------

// switchOn says whether a room allows a type's switch: a switch that was never set is on. Call with mu held.
func (b *callBook) switchOn(key, name string) bool {
	v, ok := b.sw[key][name]
	return !ok || v
}

// setSwitch remembers a switch of a room and reports whether the value changed (a switch that was
// never set is on). The book is bounded like the calls themselves. Call with mu held.
func (b *callBook) setSwitch(key, name string, on bool) bool {
	if b.sw == nil {
		b.sw = map[string]map[string]bool{}
	}
	room, ok := b.sw[key]
	if !ok {
		if len(b.sw) >= maxGroupCalls {
			for k := range b.sw { // bounded: one stale room goes, not the whole book
				delete(b.sw, k)
				break
			}
		}
		room = map[string]bool{}
		b.sw[key] = room
	}
	old, had := room[name]
	room[name] = on
	if !had {
		return !on
	}
	return old != on
}

// switchesOf is a copy of the switches a room has set. Call with mu held.
func (b *callBook) switchesOf(key string) map[string]bool {
	room := b.sw[key]
	if len(room) == 0 {
		return nil
	}
	out := make(map[string]bool, len(room))
	for k, v := range room {
		out[k] = v
	}
	return out
}

// applySwitches sets the switches of the registry that a message names and returns the ones it set,
// and whether any of them changed. A name the registry does not know, a value that is no boolean, and
// names past the bound are ignored. Call with mu held.
func (b *callBook) applySwitches(r *eventRegistry, key string, in map[string]json.RawMessage) (applied map[string]bool, changed bool) {
	names := make([]string, 0, len(in))
	for n := range in {
		names = append(names, n)
	}
	sort.Strings(names)
	if len(names) > maxSwitchNames {
		names = names[:maxSwitchNames]
	}
	for _, n := range names {
		var v bool
		if !r.knownSwitch(n) || json.Unmarshal(in[n], &v) != nil {
			continue
		}
		if applied == nil {
			applied = map[string]bool{}
		}
		applied[n] = v
		if b.setSwitch(key, n, v) {
			changed = true
			if n == "dice" {
				b.diceClear(key) // a change of the dice switch frees the room's slots (dice.md section 6.4)
			}
		}
	}
	return applied, changed
}

// switchesWire turns switches into the member "s" of a message.
func switchesWire(in map[string]bool) map[string]json.RawMessage {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]json.RawMessage, len(in))
	for k, v := range in {
		if v {
			out[k] = json.RawMessage("true")
		} else {
			out[k] = json.RawMessage("false")
		}
	}
	return out
}

// cfgEvent is the event for the screen that a setting of switches makes.
func cfgEvent(group, room, callID string, applied map[string]bool) GroupEvent {
	ev := GroupEvent{Kind: "callcfg", Group: group, Room: room, CallID: callID, Switches: applied}
	if v, ok := applied["throw"]; ok {
		ev.Throws = &v
	}
	return ev
}

// RoomSwitches is what this node knows of the switches of a room (name -> on); a name that is absent
// was never set and is on.
func (a *App) RoomSwitches(group, room string) map[string]bool {
	a.gc.mu.Lock()
	defer a.gc.mu.Unlock()
	return a.gc.switchesOf(callKey(group, room))
}

// SetRoomSwitch turns a type of the room's events on or off. Only one who moderates the room may. The
// setting is the room's, not the call's: it survives the call and is sent to the call's members as a
// call event ("tcfg" for the throw, as the first version sent it, "rcfg" for the others), never as a
// field of an event.
func (a *App) SetRoomSwitch(ctx context.Context, group, room, name string, allowed bool) error {
	if room == "" || !a.registry().knownSwitch(name) {
		return ErrBadGroup
	}
	cv, c, err := a.callEnv(group, room)
	if err != nil {
		return err
	}
	l := cv.Log()
	if !l.RightsIn(c, l.Self(), room).Moderate {
		return ErrNoRight
	}
	now := a.nowT()
	self := a.selfNodeHex()
	key := callKey(group, room)
	a.gc.mu.Lock()
	a.gc.setSwitch(key, name, allowed)
	g := a.gc.live(key, now)
	callID := ""
	var to [][32]byte
	var sevs []GroupEvent
	var spost []func()
	if g != nil {
		callID = g.CallID
		to = callNodes(g.in, self)
		if name == "stage" && !allowed {
			sevs, spost = a.stageSwitchedOff(g, key)
		}
	}
	all := a.gc.switchesOf(key)
	a.gc.mu.Unlock()
	a.stageFinish(sevs, spost)
	if callID != "" {
		if name == "throw" {
			a.callSend(ctx, to, callWire{V: 1, K: "tcfg", G: group, R: room, C: callID, X: &allowed})
		} else {
			a.callSend(ctx, to, callWire{V: 1, K: "rcfg", G: group, R: room, C: callID, S: switchesWire(all)})
		}
	}
	a.emitGroup(cfgEvent(group, room, callID, map[string]bool{name: allowed}))
	return nil
}

// ---- sending and receiving ---------------------------------------------------------------------------------

// sendCallEvent sends an event of a registered type to the members of the room's call and tells this
// node's screen at once. It passes the steps a receiver passes (call-events.md §4), so a refusal is
// known on this side, and the receivers judge it again.
func (a *App) sendCallEvent(ctx context.Context, et *eventType, group, room, callID string, w callWire) error {
	if room == "" || callID == "" || len(callID) > maxCallID {
		return ErrBadGroup
	}
	p, ok := et.Decode(&w)
	if !ok {
		return ErrBadGroup
	}
	cv, c, err := a.callEnv(group, room)
	if err != nil {
		return err
	}
	l := cv.Log()
	now := a.nowT()
	self := a.selfNodeHex()
	key := callKey(group, room)
	a.gc.mu.Lock()
	g := a.gc.live(key, now)
	if g == nil || g.CallID != callID {
		a.gc.mu.Unlock()
		return ErrNoCall
	}
	if _, in := g.in[self]; !in {
		a.gc.mu.Unlock()
		return ErrNoCall
	}
	if !et.mayBeSentBy(self, g.From, l.RightsIn(c, l.Self(), room).Moderate) {
		a.gc.mu.Unlock()
		return ErrNoRight
	}
	if et.Switch != "" && !a.gc.switchOn(key, et.Switch) {
		a.gc.mu.Unlock()
		return et.offErr()
	}
	if !a.gc.rate().admit(key+"\x00"+et.Kind+"\x00"+self, et.Burst, et.Window, now) {
		a.gc.mu.Unlock()
		return et.fastErr()
	}
	to := callNodes(g.in, self)
	a.gc.mu.Unlock()
	w.V, w.K, w.G, w.R, w.C = 1, et.Kind, group, room, callID
	a.callSend(ctx, to, w)
	ev := GroupEvent{Kind: et.Screen, Group: group, Room: room, From: self, CallID: callID}
	et.Fill(&ev, p)
	a.emitGroup(ev)
	return nil
}

// mayBeSentBy applies the type's "who" to the sender.
func (et *eventType) mayBeSentBy(sender, host string, moderator bool) bool {
	switch et.Who {
	case whoModerator:
		return moderator
	case whoHost:
		return moderator || sender == host
	default:
		return true // a member of the call: the caller has checked that the sender is in it
	}
}

// receiveCallEvent is what a node does with an event of a registered type from a member (steps 4 to 8 of
// call-events.md §3.1). It returns the event for the screen, or nil: every refusal is silence. Call with
// mu held; g is the call this node knows in the room, nil if none.
func (a *App) receiveCallEvent(et *eventType, w *callWire, key, fromHex string, moderator bool, g *gcall, now time.Time) *GroupEvent {
	if w.R == "" || g == nil || g.CallID != w.C {
		return nil
	}
	p, ok := et.Decode(w)
	if !ok {
		return nil
	}
	if _, in := g.in[fromHex]; !in || !et.mayBeSentBy(fromHex, g.From, moderator) {
		return nil
	}
	if et.Switch != "" && !a.gc.switchOn(key, et.Switch) {
		return nil
	}
	if !a.gc.rate().admit(key+"\x00"+et.Kind+"\x00"+fromHex, et.Burst, et.Window, now) {
		return nil
	}
	if et.Stateful != nil {
		evs, post := et.Stateful(a, p, w, key, fromHex, g, now)
		a.gc.stashEvs = append(a.gc.stashEvs, evs...)
		a.gc.stashPost = append(a.gc.stashPost, post...)
		return nil
	}
	ev := &GroupEvent{Kind: et.Screen, Group: w.G, From: fromHex, CallID: w.C, Room: w.R}
	et.Fill(ev, p)
	return ev
}

// takeStash hands over what a stateful type produced while the lock was held. Call with mu held.
func (b *callBook) takeStash() ([]GroupEvent, []func()) {
	evs, post := b.stashEvs, b.stashPost
	b.stashEvs, b.stashPost = nil, nil
	return evs, post
}

// parseCallWire reads one call announcement: the JSON after the prefix, within the size of its type. It
// reports the message and its type (nil for a lifecycle kind), or false for a message that is dropped.
func parseCallWire(r *eventRegistry, md string) (callWire, *eventType, bool) {
	var w callWire
	if len(md) > maxCallWire || len(md) < len(callPrefix) || md[:len(callPrefix)] != callPrefix {
		return w, nil, false
	}
	if !door.ExactKeys(md) { // Go reads keys without regard to case: a registry member under another spelling is dropped whole
		return w, nil, false
	}
	if json.Unmarshal([]byte(md[len(callPrefix):]), &w) != nil || w.V != 1 || len(w.C) > maxCallID || len(w.O) > maxCallID ||
		!callPeerHex(w.D) || !callNodeHex(w.F) || w.AG != nil && *w.AG > maxRoomAge || w.NM < 0 || w.NM > maxInCall || !validRoomNonce(w.NC) {
		return w, nil, false
	}
	// who enters a voice room names no call: there may be none yet
	if w.K == "enter" {
		return w, nil, w.R != "" && w.C == ""
	}
	if w.C == "" {
		return w, nil, false
	}
	switch w.K {
	case "call", "alive":
		// the form d1. and the door members go together (services.md 9.4.3): any announcement that has one
		// without the other, or that is malformed, is dropped whole
		if w.DV != 0 || strings.HasPrefix(w.C, door.IDPrefix) {
			if _, ok := door.DecodeMsg(md); !ok {
				return w, nil, false
			}
		}
		return w, nil, true
	case "end", "leave", "tcfg", "rcfg":
		return w, nil, true
	case "knock", "knockcancel", "admit":
		if _, ok := door.DecodeMsg(md); !ok {
			return w, nil, false
		}
		return w, nil, true
	}
	et := r.types[w.K]
	if et == nil || len(md) > et.Size {
		return w, nil, false
	}
	return w, et, true
}
