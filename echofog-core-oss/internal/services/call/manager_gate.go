package call

import (
	"time"

	"github.com/echofog/echofog-core/internal/services/call/internal/calllog"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// SetMemberGate gives the call the app's answers about the group it belongs to. gate: whether a peer
// may be in the call; false for a peer whose account is no longer a member, or may no longer speak in
// the room, or is not known. gone: whether a peer is known to be out of it; false when nothing is known.
// A call that belongs to no group is the gate's to allow. Both are called with the manager's lock held
// and must not call back into the manager. Seats of a call with a door have their own rule and do not
// ask gate.
func (m *CallManager) SetMemberGate(gate, gone func(roomID string, peer types.PeerID) bool) {
	m.mu.Lock()
	m.memberGate, m.memberGone = gate, gone
	m.mu.Unlock()
}

func (m *CallManager) gateAllowsLocked(room *ActiveRoomState, peer types.PeerID) bool {
	return isDoorCall(room) || m.memberGate == nil || m.memberGate(room.CallID, peer)
}

func (m *CallManager) goneLocked(room *ActiveRoomState, peer types.PeerID) bool {
	return peer != m.selfID && m.memberGone != nil && m.memberGone(room.CallID, peer)
}

// markGoneLocked reads again who of the call is out of the group. Nothing signed by one of them is
// taken any more, whatever it says (room.cut).
func (m *CallManager) markGoneLocked(room *ActiveRoomState) {
	cut := map[types.PeerID]bool{}
	note := func(p types.PeerID) {
		if m.goneLocked(room, p) {
			cut[p] = true
		}
	}
	for p := range room.cut {
		note(p)
	}
	for p := range room.ConnectedPeers {
		note(p)
	}
	note(room.Coordinator)
	room.cut = cut
}

// EvictOutsiders reads the group of the call again, as after a change of it. The coordinator takes out
// the members the gate does not allow. Another member whose coordinator is gone stops following it and
// elects a successor at once: the removal is known from the log, there is no silence to wait for.
// Nobody is banned from the call: the gate answers again when they come back.
func (m *CallManager) EvictOutsiders(roomID string) {
	m.mu.Lock()
	defer m.unlockAndFlush()
	room := m.activeRoom
	if room == nil || room.CallID != roomID {
		return
	}
	m.markGoneLocked(room)
	if room.IsCoordinator {
		m.evictLocked(room, func(p types.PeerID) bool { return !m.gateAllowsLocked(room, p) })
		return
	}
	if !room.cut[room.Coordinator] || !room.everJoined {
		return
	}
	m.logger.Warn("The coordinator is out of the group, electing a new one", "call_id", calllog.Call(room.CallID),
		"coordinator", calllog.Peer(room.Coordinator))
	if room.cut[room.candidate] {
		room.candidate = types.PeerID{}
	}
	room.LastCoordPulse = time.Time{}
	m.electLocked(room, m.now())
}

func (m *CallManager) evictLocked(room *ActiveRoomState, out func(types.PeerID) bool) {
	var gone []types.PeerID
	for p := range room.ConnectedPeers {
		if p != m.selfID && out(p) {
			gone = append(gone, p)
		}
	}
	for _, p := range gone {
		if kicked, err := m.encodeLocked(room, signaling.ActionKicked, "not a member"); err == nil && m.sender != nil {
			sender, log := m.sender, m.logger
			kicked = m.sealSignalLocked(room, p, kicked)
			go func() {
				if err := sender.SendRawFrame(p, transport.Signal, kicked); err != nil {
					log.Debug("Could not tell a removed member", "err", err)
				}
			}()
		}
		m.removeMemberLocked(room, p, "kicked")
	}
}
