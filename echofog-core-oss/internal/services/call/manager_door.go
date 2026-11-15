package call

import (
	"crypto/ed25519"
	"crypto/sha256"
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
	issuer  map[[16]byte]types.PeerID // which asked device issued which challenge
	joinTo  map[types.PeerID]bool     // the devices a ticket-join was sent to
	started bool
	// seq counts the manifests this node signed as coordinator; held is the newest verified manifest it
	// has (its own, or the coordinator's flooded one) and heldPeers who may be elected from it.
	seq  uint64
	held *door.Manifest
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
		m.doors.issuer, m.doors.joinTo = nil, nil
		m.doors.seq, m.doors.held = 0, nil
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
	// Whoever answered is only a candidate: a member who is no coordinator can answer with a challenge of its own
	// invention. Nothing is decided here. The app puts every challenge into the knock, the opener signs a ticket
	// for each, and the join goes to each issuer with its own ticket; only the coordinator takes one.
	if m.doors.issuer == nil {
		m.doors.issuer = map[[16]byte]types.PeerID{}
	}
	if len(m.doors.issuer) < door.MaxOffers*4 {
		m.doors.issuer[ch] = env.Sender
	}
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
		m.ensureConnectedLocked(p)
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
	t, ok := door.ReadTicket(ticket)
	issuer, known := m.doors.issuer[t.Challenge]
	if !ok || !known {
		return ErrNotInCall // a ticket for a challenge no asked device issued: there is nobody to send it to
	}
	if m.doors.joinTo == nil {
		m.doors.joinTo = map[types.PeerID]bool{}
	}
	m.doors.joinTo[issuer] = true
	m.doors.ticket = append([]byte(nil), ticket...)
	m.ensureConnectedLocked(issuer)
	m.sendJoinToLocked(room, issuer) // each ticket goes to the device that issued its challenge, and only there
	return nil
}

// doorLearnCoordinatorLocked takes as the coordinator the device that answered a ticket-join with the room's
// own signals (the key, the room sync), not the device that answered an ask: the first is the proof that a
// ticket was taken.
func (m *CallManager) doorLearnCoordinatorLocked(room *ActiveRoomState, from types.PeerID, a signaling.SignalAction) {
	if a != signaling.ActionRoomSync && a != signaling.ActionMediaKey {
		return
	}
	if !isDoorCall(room) || room.IsCoordinator || room.joined || m.doors.room != room || !m.doors.joinTo[from] || from == room.Coordinator {
		return
	}
	room.Coordinator = from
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

// ---- the door's manifest and a change of coordinator (services.md 9.4.6)

func doorNodeOf(env DoorEnv) func(door.Peer) (door.Node, bool) {
	return func(p door.Peer) (door.Node, bool) { return env.NodeOf(types.PeerID(p)) }
}

// doorPublishLocked signs the door's manifest and floods it over the voice tree: every seat, the journal of
// the peers that left or were kicked, and the return graces, with a sequence number that only grows. The
// coordinator publishes before a successor needs it: after every seat change and after a takeover.
func (m *CallManager) doorPublishLocked(room *ActiveRoomState) {
	if !isDoorCall(room) || !room.IsCoordinator || m.signer == nil || room.Dispatcher == nil {
		return
	}
	d := m.doorOfLocked(room)
	if d == nil {
		return
	}
	m.doors.seq++
	mf := d.Snapshot(m.doors.seq, room.Epoch)
	sig := mf.SignWith(m.signer.CreateSignature)
	if sig == nil {
		return
	}
	pub := m.signer.GetMyPubKey()
	key := append([]byte{1}, pub[:]...)
	m.doors.held = &mf
	m.floodLocked(room, signaling.ActionDoorManifest, signaling.DoorManifestPayload{Blob: door.Blob(mf.Bytes(), sig), Key: key})
}

// doorTakeManifestLocked takes the coordinator's flooded door manifest: its key must be the coordinator's
// (the key's hash is the sender's ID), its signature must verify, it must be for this call, and its sequence
// must be newer than the one held. It returns whether the signal is relayed on.
func (m *CallManager) doorTakeManifestLocked(room *ActiveRoomState, env *signaling.CallSignalEnvelope) bool {
	if !isDoorCall(room) {
		return false
	}
	var p signaling.DoorManifestPayload
	if decodePayload(env.Payload, &p) != nil || len(p.Key) != 33 || p.Key[0] != 1 {
		return m.rejectLocked(room, env, "malformed door manifest", true)
	}
	h1, h2 := sha256.Sum256(p.Key), sha256.Sum256(p.Key[1:])
	if types.PeerID(h1) != env.Sender && types.PeerID(h2) != env.Sender {
		return m.rejectLocked(room, env, "door manifest key is not the coordinator's", true)
	}
	b, sig, ok := door.SplitBlob(p.Blob)
	if !ok || !door.VerifyManifest(ed25519.PublicKey(p.Key[1:]), b, sig) {
		return m.rejectLocked(room, env, "door manifest signature", true)
	}
	mf, err := door.ParseManifest(b)
	if err != nil || mf.CallID != room.CallID {
		return m.rejectLocked(room, env, "door manifest of another call", true)
	}
	m.doorRoomLocked(room)
	if m.doors.held != nil && mf.Seq <= m.doors.held.Seq {
		return false // an old copy
	}
	m.doors.held = &mf
	return true
}

// doorTakeOverLocked makes the door of a node that has just become the coordinator: the seats, the journal
// of those removed and the graces of the newest manifest it holds, and every member it knows that no manifest
// lists yet. A peer the journal names is not brought back by a stale manifest. Its own challenges are its own:
// none of the old coordinator's is carried over, so an old ticket finds none.
func (m *CallManager) doorTakeOverLocked(room *ActiveRoomState) {
	if !isDoorCall(room) || m.doors.env == nil {
		return
	}
	m.doorRoomLocked(room)
	m.doors.door = nil
	d := m.doorOfLocked(room)
	if d == nil {
		return
	}
	nodeOf := doorNodeOf(m.doors.env)
	if h := m.doors.held; h != nil {
		d.Restore(*h, nodeOf)
		m.doors.seq = h.Seq
	}
	for p := range room.ConnectedPeers {
		if p == m.selfID {
			continue
		}
		if n, ok := nodeOf(door.Peer(p)); ok {
			d.Adopt(door.Peer(p), n, room.memberSK[p])
		}
	}
}

// doorEligibleLocked says whether this node may lead a call with a door: it knows doors and holds a copy of
// the group log (services.md 9.4.6).
func (m *CallManager) doorEligibleLocked(room *ActiveRoomState) bool {
	if m.doors.env == nil {
		return false
	}
	cfg, ok := m.doors.env.Door(room.CallID)
	return ok && cfg.CallID == room.CallID && cfg.Log != nil && cfg.Log.HasLog()
}

// doorNarrowElectionLocked leaves only the candidates a call with a door may elect: seats of the newest
// manifest this node holds that no journal names, and this node itself only if it may lead. With no manifest
// nobody qualifies and the call stalls (fail closed).
func (m *CallManager) doorNarrowElectionLocked(room *ActiveRoomState, alive map[types.PeerID]bool) {
	if !isDoorCall(room) {
		return
	}
	m.doorRoomLocked(room)
	if !m.doorEligibleLocked(room) {
		delete(alive, m.selfID)
	}
	h := m.doors.held
	if h == nil {
		for p := range alive {
			delete(alive, p)
		}
		return
	}
	in := map[types.PeerID]bool{}
	for _, e := range h.Seats {
		in[types.PeerID(e.Peer)] = true
	}
	for _, e := range h.Removed {
		delete(in, types.PeerID(e.Peer))
	}
	for p := range alive {
		if !in[p] {
			delete(alive, p)
		}
	}
}
