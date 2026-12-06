package app

import (
	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// The calls of a group without a door (a voice room, a group call) are known to whoever got their
// invite, and a removed member keeps it. So the coordinator reads the group again at every join and
// whenever the group changes (services.md 9.3).

// memberGated is the call layer that takes the gate of members.
type memberGated interface {
	SetMemberGate(gate, gone func(roomID string, peer types.PeerID) bool)
	EvictOutsiders(roomID string)
}

type groupRoom struct{ group, room, id string }

// callGone says whether a call peer is known to be out of the group of roomID: its account is known and
// the log of the group holds it no member that may speak there.
func (a *App) callGone(roomID string, peer types.PeerID) bool {
	l, node, found, known := a.callSeat(roomID, peer)
	return found && known && !l.Member(node)
}

// callSeat finds the group call of roomID whose log this node holds, and the account of the peer.
func (a *App) callSeat(roomID string, peer types.PeerID) (l doorLog, node [32]byte, found, known bool) {
	a.dr.mu.Lock()
	nodeOf := a.dr.nodeOf
	a.dr.mu.Unlock()
	if nodeOf == nil || a.cfg.Groups == nil || a.cfg.Convs == nil {
		return doorLog{}, node, false, false
	}
	for _, c := range a.openGroupCalls() {
		if c.id != roomID {
			continue
		}
		l = doorLog{a: a, c: convlog.Group(c.group), room: c.room}
		if !l.HasLog() {
			break
		}
		node, known = nodeOf(peer)
		return l, node, true, known
	}
	return doorLog{}, node, false, false
}

// openGroupCalls lists the live calls of the groups, by the id the call layer knows.
func (a *App) openGroupCalls() []groupRoom {
	now := a.nowT()
	a.gc.mu.Lock()
	defer a.gc.mu.Unlock()
	var out []groupRoom
	for k := range a.gc.m {
		if g := a.gc.live(k, now); g != nil {
			group, room, _ := splitKey(k)
			out = append(out, groupRoom{group, room, managerRoomID(g.CallID)})
		}
	}
	return out
}

// callGate says whether a call peer may be in the call of roomID. It allows what is no group's call,
// and refuses a device whose account is not known.
func (a *App) callGate(roomID string, peer types.PeerID) bool {
	l, node, found, known := a.callSeat(roomID, peer)
	return !found || known && l.Member(node)
}

// callSweep has the call layer read the members of the group's calls again.
func (a *App) callSweep(group string) {
	a.dr.mu.Lock()
	calls, _ := a.dr.calls.(memberGated)
	a.dr.mu.Unlock()
	if calls == nil {
		return
	}
	for _, c := range a.openGroupCalls() {
		if c.group == group {
			calls.EvictOutsiders(c.id)
		}
	}
}
