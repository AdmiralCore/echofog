package node

import "github.com/echofog/echofog-core/pkg/api/types"

// attachDoor connects the door of a voice room (MSG-KNOCK-1b): the app layer answers the call layer's
// questions about groups, and the call layer hands challenges back to the app that knocks.
func (s *v2Stack) attachDoor() {
	if s.ap == nil || s.calls == nil || s.rt == nil {
		return
	}
	s.calls.SetDoorEnv(s.ap.DoorEnv())
	s.ap.SetDoorCalls(s.calls)
	rt := s.rt
	s.ap.SetDoorDeviceNode(func(p types.PeerID) ([32]byte, bool) { return rt.CallPeerNode([32]byte(p)) })
}
