package app

import (
	"context"
	"encoding/hex"
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/v2/call/dice"
)

// Fair dice and coin in a call (MSG-DICE-1, docs/protocol/v2/dice.md): a type of the registry of call-events.md with
// a state. The rules of a roll are in internal/v2/call/dice; this file is the node around it: the registry
// entry, the room's engine, the sends, the timers and the events for the screen.

var (
	// ErrDiceTooMany: the call has more than 32 members, too many for a roll (dice.md section 6.3).
	ErrDiceTooMany = errors.New("app: too many people in the call for a roll")
	// ErrDiceUnderWay: two rolls are under way in the room, or the sender has one.
	ErrDiceUnderWay = errors.New("app: a roll is under way")
	// ErrDiceOff: this node does not take part in rolls (a fresh member, or the person chose not to).
	ErrDiceOff = errors.New("app: this node does not take part in rolls")
	// ErrDiceSides: a number of sides that is not one of the seven.
	ErrDiceSides = errors.New("app: not a die")
	// ErrDiceTooFast: a second roll of one sender within 10 s.
	ErrDiceTooFast = errors.New("app: rolls too fast")
	// ErrDiceSwitchOff: the room has dice off.
	ErrDiceSwitchOff = errors.New("app: dice are off in this room")
)

// DiceView is what the screen draws of a roll (the event calldice of dice.md section 14). It carries no
// secret and no commitment.
type DiceView struct {
	Roll     string   // the roll id, 32 hex characters
	Opener   string   // the opener's node ID
	Sides    int      // 2 is the coin
	Phase    string   // open, close, result, void, uncheckable, info
	Parts    []string // the participants' node IDs: the composition of the roll
	Value    int      // result: 1..Sides
	Verified bool     // result: every check of dice.md section 8 held on this node
	Reroll   int      // the number of void rolls in a row in the room before this one
	Reason   string   // void: noreveal, left, late, mismatch, equivocation, twoviews, expired; info: lateview
	AtFault  []string // void: the accounts at fault
}

type diceRoom struct {
	eng     *dice.Engine
	host    *diceHost
	group   string
	room    string
	callID  string
	out     []dice.Event
	evs     []GroupEvent
	timer   *time.Timer
	wakeAt  time.Time
	stopped bool
}

// diceHost is the engine's view of the node. Its methods run with a.gc.mu held by whoever calls the engine.
type diceHost struct {
	a  *App
	dr *diceRoom
}

func (h *diceHost) call() *gcall { return h.a.gc.m[callKey(h.dr.group, h.dr.room)] }

func (h *diceHost) InCall(id dice.ID) bool {
	g := h.call()
	if g == nil {
		return false
	}
	_, in := g.in[hex.EncodeToString(id[:])]
	return in
}

func (h *diceHost) Fresh(id dice.ID) bool {
	if f := h.a.cfg.MemberFresh; f != nil {
		return f(h.dr.group, id)
	}
	return h.a.memberFresh(h.dr.group, id)
}

func (h *diceHost) CallSize() int {
	if g := h.call(); g != nil {
		return len(g.in)
	}
	return 0
}

func (h *diceHost) ImpairedSince(t time.Time) bool {
	if f := h.a.cfg.Impaired; f != nil {
		return f(t)
	}
	return h.a.dg.impairedSince(t)
}

func (h *diceHost) Send(ev dice.Event) { h.dr.out = append(h.dr.out, ev) }

func diceID(hexID string) (id dice.ID, ok bool) {
	b, err := hex.DecodeString(hexID)
	if err != nil || len(b) != 32 {
		return id, false
	}
	copy(id[:], b)
	return id, true
}

func hexIDs(ids []dice.ID) []string {
	if len(ids) == 0 {
		return nil
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = hex.EncodeToString(id[:])
	}
	return out
}

// engine returns the room's engine for the call g, making it when there is none or the call is another.
// Call with a.gc.mu held.
func (a *App) diceEngine(key, group, room string, g *gcall) *diceRoom {
	if a.gc.dice == nil {
		a.gc.dice = map[string]*diceRoom{}
	}
	dr := a.gc.dice[key]
	if dr != nil && dr.callID == g.CallID {
		return dr
	}
	if dr != nil {
		dr.stop()
	}
	dr = &diceRoom{group: group, room: room, callID: g.CallID}
	dr.host = &diceHost{a: a, dr: dr}
	self, _ := diceID(a.selfNodeHex())
	dr.eng = dice.New(dice.Config{Self: self, Ctx: dice.Ctx{G: group, R: room, C: g.CallID}, Host: dr.host,
		Out: func(o dice.Output) { dr.evs = append(dr.evs, a.diceEvent(dr, o)) }})
	dr.eng.SetParticipating(!a.gc.diceOptOut)
	if len(a.gc.dice) >= maxGroupCalls {
		for k, o := range a.gc.dice { // bounded: one stale room goes
			o.stop()
			delete(a.gc.dice, k)
			break
		}
	}
	a.gc.dice[key] = dr
	return dr
}

func (dr *diceRoom) stop() {
	dr.stopped = true
	if dr.timer != nil {
		dr.timer.Stop()
	}
}

func (a *App) diceEvent(dr *diceRoom, o dice.Output) GroupEvent {
	return GroupEvent{Kind: "calldice", Group: dr.group, Room: dr.room, CallID: dr.callID, From: hex.EncodeToString(o.Opener[:]),
		Dice: &DiceView{Roll: hex.EncodeToString(o.Roll[:]), Opener: hex.EncodeToString(o.Opener[:]), Sides: o.Sides, Phase: o.Phase,
			Parts: hexIDs(o.Parts), Value: o.Value, Verified: o.Verified, Reroll: o.Reroll, Reason: o.Reason, AtFault: hexIDs(o.AtFault)}}
}

// drain takes what the engine produced: the events for the screen, and a send of its phases to the call's members.
// It arms the timer for the engine's next deadline. Call with a.gc.mu held; the returned functions run after it is
// released.
func (a *App) diceDrain(key string, dr *diceRoom, g *gcall, now time.Time) ([]GroupEvent, []func()) {
	evs := dr.evs
	dr.evs = nil
	var post []func()
	if outs := dr.out; len(outs) > 0 {
		dr.out = nil
		to := callNodes(g.in, a.selfNodeHex())
		group, room, callID := dr.group, dr.room, dr.callID
		post = append(post, func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			for _, ev := range outs {
				a.callSend(ctx, to, callWire{V: 1, K: "dice", G: group, R: room, C: callID, E: ev.JSON()})
			}
		})
	}
	if t, ok := dr.eng.NextWake(); ok && !dr.stopped {
		d := t.Sub(now)
		if d < 0 {
			d = 0
		}
		if dr.timer == nil || dr.wakeAt.After(t) || !dr.wakeAt.After(now) {
			if dr.timer != nil {
				dr.timer.Stop()
			}
			dr.wakeAt = t
			after := a.gc.diceAfter
			if after == nil {
				after = func(d time.Duration, f func()) *time.Timer { return time.AfterFunc(d, f) }
			}
			dr.timer = after(d, func() { a.diceTick(key, dr) })
		}
	}
	return evs, post
}

// diceTick runs the timers of a room's engine.
func (a *App) diceTick(key string, dr *diceRoom) {
	now := a.nowT()
	a.gc.mu.Lock()
	cur := a.gc.dice[key]
	g := a.gc.m[key]
	if cur != dr || dr.stopped || g == nil || g.CallID != dr.callID {
		a.gc.mu.Unlock()
		return
	}
	dr.wakeAt = time.Time{}
	dr.eng.Tick(now)
	evs, post := a.diceDrain(key, dr, g, now)
	a.gc.mu.Unlock()
	for _, ev := range evs {
		a.emitGroup(ev)
	}
	for _, f := range post {
		f()
	}
}

// diceGone tells the room's engine that a member left the call. Call with a.gc.mu held.
func (a *App) diceGone(key, fromHex string, g *gcall, now time.Time) ([]GroupEvent, []func()) {
	dr := a.gc.dice[key]
	id, ok := diceID(fromHex)
	if dr == nil || g == nil || !ok || dr.callID != g.CallID {
		return nil, nil
	}
	dr.eng.Gone(id, now)
	return a.diceDrain(key, dr, g, now)
}

// diceClear drops the rolls under way in a room, as a change of the room's switch does (dice.md section 6.4). Call
// with a.gc.mu held.
func (b *callBook) diceClear(key string) {
	if dr := b.dice[key]; dr != nil {
		dr.eng.Clear()
	}
}

// receiveDice is the stateful entry of the registry: a phase of a roll from a member of the call, after the checks of
// call-events.md section 3.1 passed. Call with a.gc.mu held.
func (a *App) receiveDice(p callPayload, w *callWire, key, fromHex string, g *gcall, now time.Time) ([]GroupEvent, []func()) {
	from, ok := diceID(fromHex)
	if !ok || p.Dice == nil {
		return nil, nil
	}
	// one open of a sender in ten seconds, whatever frees its slot (dice.md section 6.2): the receiver counts, not the sender
	if p.Dice.Ph == dice.PhaseOpen && !a.gc.rate().admit(key+" diceopenrx "+fromHex, 1, 10*time.Second, now) {
		return nil, nil
	}
	dr := a.diceEngine(key, w.G, w.R, g)
	dr.eng.Handle(from, *p.Dice, now)
	return a.diceDrain(key, dr, g, now)
}

// RollDice opens a roll of n sides (2 is the coin) in the call of a voice room: this node is the opener. The roll goes
// on by itself; the screen is told through calldice events.
func (a *App) RollDice(ctx context.Context, group, room, callID string, sides int) error {
	if room == "" || callID == "" || len(callID) > maxCallID {
		return ErrBadGroup
	}
	if !dice.ValidSides(sides) {
		return ErrDiceSides
	}
	cv, c, err := a.callEnv(group, room)
	if err != nil {
		return err
	}
	l := cv.Log()
	if !l.RightsIn(c, l.Self(), room).Voice {
		return ErrNoRight
	}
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
	if !a.gc.switchOn(key, "dice") {
		a.gc.mu.Unlock()
		return ErrDiceSwitchOff
	}
	if !a.gc.rate().admit(key+"\x00diceopen\x00"+self, 1, 10*time.Second, now) {
		a.gc.mu.Unlock()
		return ErrDiceTooFast
	}
	dr := a.diceEngine(key, group, room, g)
	if err := dr.eng.Open(sides, now); err != nil {
		a.gc.mu.Unlock()
		switch {
		case errors.Is(err, dice.ErrTooMany):
			return ErrDiceTooMany
		case errors.Is(err, dice.ErrUnderWay):
			return ErrDiceUnderWay
		case errors.Is(err, dice.ErrNotAllowed):
			return ErrDiceOff
		case errors.Is(err, dice.ErrSides):
			return ErrDiceSides
		}
		return err
	}
	evs, post := a.diceDrain(key, dr, g, now)
	a.gc.mu.Unlock()
	for _, ev := range evs {
		a.emitGroup(ev)
	}
	for _, f := range post {
		f()
	}
	return nil
}

// SetDiceParticipation says whether this node takes part in rolls: a person may choose to only watch (dice.md
// section 2).
func (a *App) SetDiceParticipation(on bool) {
	a.gc.mu.Lock()
	defer a.gc.mu.Unlock()
	a.gc.diceOptOut = !on
	for _, dr := range a.gc.dice {
		dr.eng.SetParticipating(on)
	}
}

// registerDice adds the types of the dice.
func registerDice(r *eventRegistry) {
	r.register(eventType{
		Kind: "dice", Screen: "calldice", Size: maxCallWire, Burst: 10, Window: 10 * time.Second,
		Who: whoMember, Switch: "dice", NeverJournal: true, OffErr: ErrDiceSwitchOff, FastErr: ErrDiceTooFast,
		Decode: func(w *callWire) (callPayload, bool) {
			ev, err := dice.Decode(w.E)
			if err != nil {
				return callPayload{}, false
			}
			return callPayload{Dice: &ev}, true
		},
		Fill: func(*GroupEvent, callPayload) {},
		// a roll has state: the node runs the engine of the room (call-events.md section 6.4 of the draft of dice.md)
		Stateful: func(a *App, p callPayload, w *callWire, key, fromHex string, g *gcall, now time.Time) ([]GroupEvent, []func()) {
			return a.receiveDice(p, w, key, fromHex, g, now)
		},
	})
}
