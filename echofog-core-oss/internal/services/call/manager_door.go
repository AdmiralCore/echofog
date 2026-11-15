package call

import (
	"fmt"
	"strings"

	"github.com/echofog/echofog-core/internal/services/call/door"
	"github.com/echofog/echofog-core/internal/services/call/internal/calllog"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// The door of a voice room in the call layer (MSG-KNOCK-1b, services.md §9.4 and §9.4.13). The call layer
// knows no group: the app layer gives it DoorEnv, and the coordinator asks it who may be let in.
//
// A call whose id has the door form (door.ValidID) is a call with a door. Its coordinator takes a join only
// with a ticket for a challenge it issued itself; the room key's proof has no authority there. Every
// refusal is silence.

// DoorEnv is what the app layer gives the call layer for the calls that have a door.
type DoorEnv interface {
	// Door returns the coordinator's configuration for a call: its group, room, starter and a view of the
	// group log. ok is false for a call the app does not know (the door then stays shut).
	Door(callID string) (cfg door.Config, ok bool)
	// NodeOf maps the authenticated device a signal came from to its account.
	NodeOf(peer types.PeerID) (node [32]byte, ok bool)
	// OnChallenge tells a knocker the challenge the coordinator issued to it.
	OnChallenge(callID string, coordinator types.PeerID, ch [16]byte)
}

type doorState struct {
	env     DoorEnv
	room    *ActiveRoomState // the room the state below belongs to; it is dropped with the room
	door    *door.Door
	ticket  []byte
	asked   map[types.PeerID]bool
	started bool
}

// SetDoorEnv gives the call layer its door environment. Without one every call with a door stays shut.
func (m *CallManager) SetDoorEnv(env DoorEnv) {
	m.mu.Lock()
	m.doors.env = env
	m.mu.Unlock()
}

func (m *CallManager) doorRoomLocked(room *ActiveRoomState) {
	if m.doors.room != room {
		m.doors.room, m.doors.door, m.doors.ticket, m.doors.asked = room, nil, nil, nil
	}
}

func isDoorCall(room *ActiveRoomState) bool { return room != nil && door.ValidID(room.CallID) }

// doorOfLocked returns the coordinator's door of the room, made on first use; nil when this node is not
// the coordinator or the app does not know the call.
func (m *CallManager) doorOfLocked(room *ActiveRoomState) *door.Door {
	if !isDoorCall(room) || !room.IsCoordinator || m.doors.env == nil {
		return nil
	}
	m.doorRoomLocked(room)
	if m.doors.door == nil {
		cfg, ok := m.doors.env.Door(room.CallID)
		if !ok || cfg.CallID != room.CallID {
			return nil
		}
		cfg.Now = m.now
		m.doors.door = door.New(cfg)
	}
	return m.doors.door
}

// doorAdmitLocked decides a join: with a door, the ticket; without, the room key's proof.
func (m *CallManager) doorAdmitLocked(room *ActiveRoomState, env *signaling.CallSignalEnvelope, jp signaling.JoinPayload) bool {
	if !isDoorCall(room) {
		if !signaling.VerifyJoinProof(room.RoomKey, room.CallID, env.Sender, jp.Proof) {
			m.warnOnce("badproof:"+env.Sender.String(), "Rejected call join without valid room key proof", "peer", calllog.Peer(env.Sender))
			return false
		}
		return true
	}
	dr := m.doorOfLocked(room)
	if dr == nil {
		return false // fail closed: no door environment, no seat
	}
	node, ok := m.doors.env.NodeOf(env.Sender)
	if !ok {
		return false
	}
	seated, _ := dr.Join(door.Peer(env.Sender), node, jp.Ticket, jp.SK, fmt.Sprintf("%s/%d", env.Sender, env.MsgID))
	return seated
}

// doorAskLocked answers a knocker's ask with a challenge, or with nothing.
func (m *CallManager) doorAskLocked(room *ActiveRoomState, env *signaling.CallSignalEnvelope) {
	dr := m.doorOfLocked(room)
	if dr == nil {
		return
	}
	node, ok := m.doors.env.NodeOf(env.Sender)
	if !ok {
		return
	}
	ch, ok := dr.Ask(door.Peer(env.Sender), node)
	if !ok {
		return
	}
	m.sendLocked(room, env.Sender, signaling.ActionDoorChallenge, signaling.DoorChallengePayload{Peer: env.Sender, Ch: ch[:]})
}

// doorChallengeLocked takes a coordinator's challenge: only from a peer this node asked, naming its own
// peer, in a call with a door.
func (m *CallManager) doorChallengeLocked(room *ActiveRoomState, env *signaling.CallSignalEnvelope) {
	m.doorRoomLocked(room)
	if !isDoorCall(room) || room.IsCoordinator || m.doors.env == nil || !m.doors.asked[env.Sender] {
		return
	}
	var p signaling.DoorChallengePayload
	if decodePayload(env.Payload, &p) != nil || p.Peer != m.selfID || len(p.Ch) != 16 {
		return
	}
	var ch [16]byte
	copy(ch[:], p.Ch)
	delete(m.doors.asked, env.Sender)
	room.Coordinator = env.Sender // the one that answered is the coordinator; the join goes to it
	cb, id, from := m.doors.env, room.CallID, env.Sender
	m.later(func() { cb.OnChallenge(id, from, ch) })
}

// DoorAsk asks every one of to for a challenge for the active call, all at once (services.md §9.4.4a).
// Only the real coordinator answers; the others stay silent.
func (m *CallManager) DoorAsk(callID string, to []types.PeerID) error {
	m.mu.Lock()
	defer m.unlockAndFlush()
	room := m.activeRoom
	if room == nil || room.CallID != callID || !isDoorCall(room) || room.IsCoordinator {
		return ErrNotInCall
	}
	m.doorRoomLocked(room)
	if m.doors.asked == nil {
		m.doors.asked = map[types.PeerID]bool{}
	}
	for _, p := range to {
		m.doors.asked[p] = true
		m.sendLocked(room, p, signaling.ActionDoorAsk, nil)
	}
	return nil
}

// SetDoorTicket gives the call the opener's ticket and sends the join at once.
func (m *CallManager) SetDoorTicket(callID string, ticket []byte) error {
	m.mu.Lock()
	defer m.unlockAndFlush()
	room := m.activeRoom
	if room == nil || room.CallID != callID || !isDoorCall(room) || room.IsCoordinator {
		return ErrNotInCall
	}
	m.doorRoomLocked(room)
	m.doors.ticket = append([]byte(nil), ticket...)
	m.sendJoinLocked(room, m.now())
	return nil
}

// DoorNodeLeftGroup takes the seats of an account that left the group out of the call, as a kick does.
func (m *CallManager) DoorNodeLeftGroup(callID string, node [32]byte) {
	m.mu.Lock()
	defer m.unlockAndFlush()
	room := m.activeRoom
	if room == nil || room.CallID != callID || !room.IsCoordinator {
		return
	}
	dr := m.doorOfLocked(room)
	if dr == nil {
		return
	}
	for _, p := range dr.NodeLeftGroup(node) {
		if _, in := room.ConnectedPeers[types.PeerID(p)]; in {
			m.removeMemberLocked(room, types.PeerID(p), "kicked")
		}
	}
}

// DoorSeatNodes lists the accounts that hold a seat in the active call's door (the app's sweep of rights).
func (m *CallManager) DoorSeatNodes(callID string) [][32]byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	room := m.activeRoom
	if room == nil || room.CallID != callID || m.doors.room != room || m.doors.door == nil {
		return nil
	}
	var out [][32]byte
	for _, n := range m.doors.door.SeatNodes() {
		out = append(out, n)
	}
	return out
}

// DoorSeated says whether a peer holds a seat in the active call's door (tests, the app's screen).
func (m *CallManager) DoorSeated(callID string, peer types.PeerID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	room := m.activeRoom
	if room == nil || room.CallID != callID || m.doors.room != room || m.doors.door == nil {
		return false
	}
	return m.doors.door.Seated(door.Peer(peer))
}

func (m *CallManager) doorHoldsJoinLocked(room *ActiveRoomState) bool {
	if !isDoorCall(room) || room.IsCoordinator {
		return false
	}
	m.doorRoomLocked(room)
	return len(m.doors.ticket) == 0
}

func (m *CallManager) doorVersionLocked(room *ActiveRoomState) int {
	if isDoorCall(room) && m.doors.env != nil {
		return 1
	}
	return 0
}

func (m *CallManager) doorTicketLocked(room *ActiveRoomState) []byte {
	if !isDoorCall(room) || m.doors.room != room {
		return nil
	}
	return append([]byte(nil), m.doors.ticket...)
}

// doorRemovedLocked keeps the seat table in step with the members: silence turns the seat into a return
// grace; leaving, a kick and anything else take the seat at once.
func (m *CallManager) doorRemovedLocked(room *ActiveRoomState, peer types.PeerID, reason string) {
	if !isDoorCall(room) || m.doors.room != room || m.doors.door == nil {
		return
	}
	if reason == "timeout" || strings.HasPrefix(reason, "reported silent") {
		m.doors.door.Silent(door.Peer(peer))
		return
	}
	m.doors.door.Leave(door.Peer(peer))
}
