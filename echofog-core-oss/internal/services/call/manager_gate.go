package call

import "github.com/echofog/echofog-core/pkg/api/types"

// SetMemberGate gives the coordinator the app's answer to who may be in a call: false for a peer whose
// account is no longer a member of the group the call belongs to, or may no longer speak in the room.
// A call that belongs to no group is the gate's to allow. It is called with the manager's lock held and
// must not call back into the manager. Calls with a door have their own rule and do not ask it.
func (m *CallManager) SetMemberGate(gate func(roomID string, peer types.PeerID) bool) {}

// EvictOutsiders takes out of the call the members the gate does not allow now.
func (m *CallManager) EvictOutsiders(roomID string) {}
