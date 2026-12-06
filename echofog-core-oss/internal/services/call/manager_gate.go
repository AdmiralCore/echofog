package call

import (
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// SetMemberGate gives the coordinator the app's answer to who may be in a call: false for a peer whose
// account is no longer a member of the group the call belongs to, or may no longer speak in the room.
// A call that belongs to no group is the gate's to allow. It is called with the manager's lock held and
// must not call back into the manager. Calls with a door have their own rule and do not ask it.
func (m *CallManager) SetMemberGate(gate, gone func(roomID string, peer types.PeerID) bool) {
	m.mu.Lock()
	m.memberGate = gate
	m.mu.Unlock()
}

func (m *CallManager) gateAllowsLocked(room *ActiveRoomState, peer types.PeerID) bool {
	return isDoorCall(room) || m.memberGate == nil || m.memberGate(room.CallID, peer)
}

// EvictOutsiders takes out of the call the members the gate does not allow now. It does not ban them:
// the gate answers again when they come back.
func (m *CallManager) EvictOutsiders(roomID string) {
	m.mu.Lock()
	defer m.unlockAndFlush()
	room := m.activeRoom
	if room == nil || room.CallID != roomID || !room.IsCoordinator {
		return
	}
	var out []types.PeerID
	for p := range room.ConnectedPeers {
		if p != m.selfID && !m.gateAllowsLocked(room, p) {
			out = append(out, p)
		}
	}
	for _, p := range out {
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
