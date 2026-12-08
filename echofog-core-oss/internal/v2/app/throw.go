package app

import (
	"context"
	"encoding/hex"
	"errors"
)

// A throw at the speaker of a voice room (MSG-FUN-7): a member of the room's call throws a tomato,
// a heart, confetti or a slipper at the avatar of whoever is speaking. It travels as a call event
// (callWire, kind "throw"), never as a message of the chat, so it is not in the log, in a history or
// in convlog. The room may turn throws off: that is a room setting (kind "tcfg", announced by a
// moderator), not a field of a throw.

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
// pretend to know who is speaking: the screen picks the speaker and sends only when there is one. The
// throw is an event of the registry (call-events.md): its rate, its switch and its checks are the
// type's.
func (a *App) ThrowRoomReaction(ctx context.Context, group, room, callID, target, kind string) error {
	return a.sendCallEvent(ctx, a.registry().types["throw"], group, room, callID, callWire{Th: kind, P: target})
}

// SetRoomThrows turns throws in a voice room on or off. Only one who moderates the room (the room's
// admin) may change it: it is the "throw" switch of the room (SetRoomSwitch).
func (a *App) SetRoomThrows(ctx context.Context, group, room string, allowed bool) error {
	return a.SetRoomSwitch(ctx, group, room, "throw", allowed)
}
