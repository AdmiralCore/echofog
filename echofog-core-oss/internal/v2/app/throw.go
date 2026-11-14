package app

import (
	"context"
	"encoding/hex"
	"errors"
	"time"
)

// A throw at the speaker of a voice room (MSG-FUN-7): a member of the room's call throws a tomato,
// a heart, confetti or a slipper at the avatar of whoever is speaking. It travels as a call event
// (callWire, kind "throw"), never as a message of the chat, so it is not in the log, in a history or
// in convlog. The room may turn throws off: that is a room setting (kind "tcfg", announced by a
// moderator), not a field of a throw.

const throwEvery = 3 * time.Second

var (
	// ErrThrowsOff reports a throw in a room that has turned throws off.
	ErrThrowsOff = errors.New("app: throws are off in this room")
	// ErrThrowTooFast reports a second throw of the same person within throwEvery.
	ErrThrowTooFast = errors.New("app: too many throws")
)

// throwKinds are the projectiles a client may throw. An unknown one is refused (silence on the
// wire), so a newer client cannot make an older one draw anything it does not know.
var throwKinds = map[string]bool{"tomato": true, "heart": true, "confetti": true, "slipper": true}

func validThrowKind(s string) bool { return throwKinds[s] }

// throwsOn says whether a room allows throws: absent means yes, the moderator turns them off.
// Call with mu held.
func (b *callBook) throwsOn(key string) bool {
	v, ok := b.throws[key]
	return !ok || v
}

// setThrows remembers the room's setting. The book is bounded like the calls themselves. Call with
// mu held.
func (b *callBook) setThrows(key string, on bool) {
	if b.throws == nil {
		b.throws = map[string]bool{}
	}
	if _, ok := b.throws[key]; !ok && len(b.throws) >= maxGroupCalls {
		b.throws = map[string]bool{} // bounded: a stale setting is worth less than a growing book
	}
	b.throws[key] = on
}

// admitThrow spaces one person's throws out by throwEvery per room. Different people never block
// each other. Call with mu held; the clock is the injected one.
func (b *callBook) admitThrow(key, sender string, now time.Time) bool {
	if b.lastThrow == nil {
		b.lastThrow = map[string]time.Time{}
	}
	k := key + "\x00" + sender
	if t, ok := b.lastThrow[k]; ok && now.Sub(t) < throwEvery && !now.Before(t) {
		return false
	}
	if len(b.lastThrow) >= maxCallSenders {
		b.lastThrow = map[string]time.Time{} // bounded like the call senders' book
	}
	b.lastThrow[k] = now
	return true
}

// callNodes lists the node IDs of the members of a call as addresses, without self. Call with mu
// held.
func callNodes(in map[string]int64, self string) [][32]byte {
	out := make([][32]byte, 0, len(in))
	for s := range in {
		if s == self {
			continue
		}
		raw, err := hex.DecodeString(s)
		if err != nil || len(raw) != 32 {
			continue
		}
		var n [32]byte
		copy(n[:], raw)
		out = append(out, n)
	}
	return out
}

// ThrowRoomReaction throws a projectile at the avatar of a peer in a voice room's call. Everybody in
// the call sees it; the sender sees their own throw as well, so the screen that started it animates
// it too. The target is the call peer ID (the device ID the tiles are named by); the app does not
// pretend to know who is speaking: the screen picks the speaker and sends only when there is one.
func (a *App) ThrowRoomReaction(ctx context.Context, group, room, callID, target, kind string) error {
	if room == "" || callID == "" || len(callID) > maxCallID || !validThrowKind(kind) || target == "" || !callPeerHex(target) {
		return ErrBadGroup
	}
	if _, _, err := a.callEnv(group, room); err != nil {
		return err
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
	if !a.gc.throwsOn(key) {
		a.gc.mu.Unlock()
		return ErrThrowsOff
	}
	if !a.gc.admitThrow(key, self, now) {
		a.gc.mu.Unlock()
		return ErrThrowTooFast
	}
	to := callNodes(g.in, self)
	a.gc.mu.Unlock()
	a.callSend(ctx, to, callWire{V: 1, K: "throw", G: group, R: room, C: callID, Th: kind, P: target})
	a.emitGroup(GroupEvent{Kind: "callthrow", Group: group, Room: room, From: self, CallID: callID, Throw: kind, Target: target})
	return nil
}

// SetRoomThrows turns throws in a voice room on or off. Only one who moderates the room (the room's
// admin) may change it. The setting is the room's, not the call's: it survives the call and is sent
// to the room as a call event (kind "tcfg"), never as a field of an announcement or of a throw.
func (a *App) SetRoomThrows(ctx context.Context, group, room string, allowed bool) error {
	if room == "" {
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
	a.gc.setThrows(key, allowed)
	g := a.gc.live(key, now)
	callID := ""
	var to [][32]byte
	if g != nil {
		callID = g.CallID
		to = callNodes(g.in, self)
	}
	a.gc.mu.Unlock()
	if callID != "" {
		a.callSend(ctx, to, callWire{V: 1, K: "tcfg", G: group, R: room, C: callID, X: &allowed})
	}
	a.emitGroup(GroupEvent{Kind: "callcfg", Group: group, Room: room, CallID: callID, Throws: &allowed})
	return nil
}
