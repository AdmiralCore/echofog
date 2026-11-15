package call

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/door"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/internal/testutil"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/require"
)

// The door in the call layer: the coordinator takes a join only with a ticket for its own challenge.

type account struct {
	priv ed25519.PrivateKey
	akey [33]byte
	node [32]byte
}

func newAccount() account {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	var a account
	a.priv = priv
	a.akey[0] = 1
	copy(a.akey[1:], pub)
	a.node = sha256.Sum256(a.akey[:])
	return a
}

type fakeLog struct {
	mu      sync.Mutex
	has     bool
	members map[[32]byte]bool
	mods    map[[32]byte]bool
}

func (l *fakeLog) HasLog() bool { return l.has }
func (l *fakeLog) Member(n [32]byte) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.members[n]
}
func (l *fakeLog) Moderator(n [32]byte) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.mods[n]
}

type doorHarness struct {
	callID, group, room string
	starter             account
	log                 *fakeLog
	node                map[types.PeerID][32]byte
	mu                  sync.Mutex
	challenges          chan [16]byte
	issuers             map[[16]byte]types.PeerID
}

func (h *doorHarness) Door(id string) (door.Config, bool) {
	if id != h.callID {
		return door.Config{}, false
	}
	return door.Config{CallID: h.callID, Group: h.group, Room: h.room, Starter: h.starter.node, Log: h.log}, true
}
func (h *doorHarness) NodeOf(p types.PeerID) ([32]byte, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n, ok := h.node[p]
	return n, ok
}
func (h *doorHarness) OnChallenge(_ string, from types.PeerID, ch [16]byte) {
	h.mu.Lock()
	h.issuers[ch] = from
	h.mu.Unlock()
	h.challenges <- ch
}

func newDoorHarness(t *testing.T) *doorHarness {
	t.Helper()
	h := &doorHarness{group: "g1", room: "voice", starter: newAccount(), node: map[types.PeerID][32]byte{}, challenges: make(chan [16]byte, 4), issuers: map[[16]byte]types.PeerID{}}
	h.log = &fakeLog{has: true, members: map[[32]byte]bool{h.starter.node: true}, mods: map[[32]byte]bool{}}
	var salt [16]byte
	_, _ = rand.Read(salt[:])
	h.callID = door.CallID(h.starter.node, h.group, h.room, salt)
	return h
}

func (h *doorHarness) person(id types.PeerID, member bool) account {
	a := newAccount()
	h.mu.Lock()
	h.node[id] = a.node
	h.mu.Unlock()
	if member {
		h.log.mu.Lock()
		h.log.members[a.node] = true
		h.log.mu.Unlock()
	}
	return a
}

func doorRoom(t *testing.T, h *doorHarness, n int) (*mesh, []*testNode) {
	t.Helper()
	m := newMesh()
	nodes := make([]*testNode, n)
	for i := range nodes {
		s := newTestSigner()
		cm := newCallManager(meshPort{m, s.id()}, s, s.id())
		nodes[i] = &testNode{cm: cm, id: s.id(), log: &mediaLog{}}
		m.mu.Lock()
		m.nodes[s.id()] = cm
		m.mu.Unlock()
		cm.SetDoorEnv(h)
	}
	h.mu.Lock()
	h.node[nodes[0].id] = h.starter.node
	h.mu.Unlock()
	t.Cleanup(func() {
		for _, nd := range nodes {
			_ = nd.cm.LeaveRoom()
		}
	})
	return m, nodes
}

func joinAsStarter(t *testing.T, h *doorHarness, nd *testNode) {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key) // a door call's room key is random: nothing in a link derives it
	require.NoError(t, nd.cm.JoinRoom(h.callID, nd.id, key, tree.PeerNodeProfile{UploadKbps: 40000, MaxRelayChildren: 2}))
}

func knockAt(t *testing.T, h *doorHarness, nd *testNode, coord types.PeerID) {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key) // the knocker has no key: the coordinator issues the current one at the seat
	require.NoError(t, nd.cm.JoinRoom(h.callID, coord, key, tree.PeerNodeProfile{UploadKbps: 4000}))
}

func (h *doorHarness) ticket(opener account, peer types.PeerID, node [32]byte, ch [16]byte) []byte {
	return door.Ticket{Ver: 1, CallID: h.callID, Group: h.group, Room: h.room, Peer: door.Peer(peer), Node: node,
		OpenerKey: opener.akey, Challenge: ch}.Sign(opener.priv)
}

func memberCount(nd *testNode) int {
	s, ok := nd.cm.Snapshot()
	if !ok {
		return 0
	}
	return len(s.Members)
}

func TestDoorKnockerIsLetInByTheStartersTicket(t *testing.T) {
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, knocker := nodes[0], nodes[1]
	kacc := h.person(knocker.id, true)
	joinAsStarter(t, h, starter)
	knockAt(t, h, knocker, starter.id)

	// a call with a door takes no join before the ticket: the coordinator still has one member
	time.Sleep(300 * time.Millisecond)
	require.Equal(t, 1, memberCount(starter), "no join was sent without a ticket")

	require.NoError(t, knocker.cm.DoorAsk(h.callID, []types.PeerID{starter.id}))
	var ch [16]byte
	select {
	case ch = <-h.challenges:
	case <-time.After(testutil.Slow(3 * time.Second)):
		t.Fatal("the coordinator did not answer the ask with a challenge")
	}
	require.NoError(t, knocker.cm.SetDoorTicket(h.callID, h.ticket(h.starter, knocker.id, kacc.node, ch)))
	require.Eventually(t, func() bool { return memberCount(starter) == 2 && starter.cm.DoorSeated(h.callID, knocker.id) },
		testutil.Slow(5*time.Second), 20*time.Millisecond, "the knocker must be let in and seated")
}

func TestDoorJoinWithoutATicketIsSilence(t *testing.T) { // B9
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, knocker := nodes[0], nodes[1]
	h.person(knocker.id, true)
	joinAsStarter(t, h, starter)
	knockAt(t, h, knocker, starter.id)
	// a modified client sends a join with a junk ticket
	knocker.cm.mu.Lock()
	room := knocker.cm.activeRoom
	knocker.cm.doorRoomLocked(room)
	knocker.cm.doors.ticket = []byte("junk")
	knocker.cm.sendJoinLocked(room, knocker.cm.now())
	knocker.cm.mu.Unlock()
	time.Sleep(testutil.Slow(500 * time.Millisecond))
	require.Equal(t, 1, memberCount(starter), "a junk ticket seats nobody")
	require.False(t, starter.cm.DoorSeated(h.callID, knocker.id))
}

func TestDoorAskFromANonMemberGetsNoChallenge(t *testing.T) { // B25
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, outsider := nodes[0], nodes[1]
	h.person(outsider.id, false)
	joinAsStarter(t, h, starter)
	knockAt(t, h, outsider, starter.id)
	require.NoError(t, outsider.cm.DoorAsk(h.callID, []types.PeerID{starter.id}))
	select {
	case <-h.challenges:
		t.Fatal("a non-member must get no challenge")
	case <-time.After(testutil.Slow(500 * time.Millisecond)):
	}
}

func TestDoorWithoutAnEnvironmentTheDoorIsShut(t *testing.T) { // fail closed
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, knocker := nodes[0], nodes[1]
	starter.cm.SetDoorEnv(nil)
	kacc := h.person(knocker.id, true)
	joinAsStarter(t, h, starter)
	knockAt(t, h, knocker, starter.id)
	require.NoError(t, knocker.cm.DoorAsk(h.callID, []types.PeerID{starter.id}))
	// the knocker cannot even get a challenge; a forged ticket for a challenge of its own invention fails too
	var ch [16]byte
	_, _ = rand.Read(ch[:])
	require.Error(t, knocker.cm.SetDoorTicket(h.callID, h.ticket(h.starter, knocker.id, kacc.node, ch)),
		"a ticket for a challenge no asked device issued has nobody to go to")
	time.Sleep(testutil.Slow(500 * time.Millisecond))
	require.Equal(t, 1, memberCount(starter))
}

func TestDoorLeaveRemovesTheSeatInTheCallLayer(t *testing.T) { // A4
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, knocker := nodes[0], nodes[1]
	kacc := h.person(knocker.id, true)
	joinAsStarter(t, h, starter)
	knockAt(t, h, knocker, starter.id)
	require.NoError(t, knocker.cm.DoorAsk(h.callID, []types.PeerID{starter.id}))
	ch := <-h.challenges
	require.NoError(t, knocker.cm.SetDoorTicket(h.callID, h.ticket(h.starter, knocker.id, kacc.node, ch)))
	require.Eventually(t, func() bool { return starter.cm.DoorSeated(h.callID, knocker.id) }, testutil.Slow(5*time.Second), 20*time.Millisecond)
	require.NoError(t, knocker.cm.LeaveRoom())
	require.Eventually(t, func() bool { return !starter.cm.DoorSeated(h.callID, knocker.id) && memberCount(starter) == 1 },
		testutil.Slow(5*time.Second), 20*time.Millisecond, "leaving takes the seat at once")
}

func TestDoorNodeLeftGroupKicksTheSeat(t *testing.T) { // B28
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, knocker := nodes[0], nodes[1]
	kacc := h.person(knocker.id, true)
	joinAsStarter(t, h, starter)
	knockAt(t, h, knocker, starter.id)
	require.NoError(t, knocker.cm.DoorAsk(h.callID, []types.PeerID{starter.id}))
	ch := <-h.challenges
	require.NoError(t, knocker.cm.SetDoorTicket(h.callID, h.ticket(h.starter, knocker.id, kacc.node, ch)))
	require.Eventually(t, func() bool { return starter.cm.DoorSeated(h.callID, knocker.id) }, testutil.Slow(5*time.Second), 20*time.Millisecond)
	starter.cm.DoorNodeLeftGroup(h.callID, kacc.node)
	require.Eventually(t, func() bool { return !starter.cm.DoorSeated(h.callID, knocker.id) && memberCount(starter) == 1 },
		testutil.Slow(5*time.Second), 20*time.Millisecond)
}

// seat lets a knocker in through the whole path and waits for the seat.
func (h *doorHarness) seat(t *testing.T, starter, knocker *testNode) account {
	t.Helper()
	acc := h.person(knocker.id, true)
	knockAt(t, h, knocker, starter.id)
	require.NoError(t, knocker.cm.DoorAsk(h.callID, []types.PeerID{starter.id}))
	var ch [16]byte
	select {
	case ch = <-h.challenges:
	case <-time.After(testutil.Slow(3 * time.Second)):
		t.Fatal("no challenge")
	}
	require.NoError(t, knocker.cm.SetDoorTicket(h.callID, h.ticket(h.starter, knocker.id, acc.node, ch)))
	require.Eventually(t, func() bool { return starter.cm.DoorSeated(h.callID, knocker.id) }, testutil.Slow(5*time.Second), 20*time.Millisecond)
	return acc
}

func heldSeq(nd *testNode) (uint64, int) {
	nd.cm.mu.Lock()
	defer nd.cm.mu.Unlock()
	if nd.cm.doors.held == nil {
		return 0, 0
	}
	return nd.cm.doors.held.Seq, len(nd.cm.doors.held.Seats)
}

func TestDoorManifestIsFloodedToTheSeatedMembers(t *testing.T) { // B15
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 3)
	starter, a, b := nodes[0], nodes[1], nodes[2]
	joinAsStarter(t, h, starter)
	h.seat(t, starter, a)
	h.seat(t, starter, b)
	require.Eventually(t, func() bool {
		sa, na := heldSeq(a)
		sb, nb := heldSeq(b)
		return sa >= 2 && sb >= 2 && na == 2 && nb == 2
	}, testutil.Slow(8*time.Second), 50*time.Millisecond, "every seated member holds the coordinator's signed door manifest with both seats")
}

func TestDoorHandoverKeepsSeatsAndRefusesOldTickets(t *testing.T) { // B15, B24
	h := newDoorHarness(t)
	m, nodes := doorRoom(t, h, 4)
	starter, a, b, out := nodes[0], nodes[1], nodes[2], nodes[3]
	joinAsStarter(t, h, starter)
	h.seat(t, starter, a)
	h.seat(t, starter, b)
	require.Eventually(t, func() bool { s, n := heldSeq(a); _, nb := heldSeq(b); return s >= 2 && n == 2 && nb == 2 }, testutil.Slow(8*time.Second), 50*time.Millisecond)

	// the outsider's challenge and ticket, signed by the starter, but not yet used
	oacc := h.person(out.id, true)
	knockAt(t, h, out, starter.id)
	require.NoError(t, out.cm.DoorAsk(h.callID, []types.PeerID{starter.id}))
	var och [16]byte
	select {
	case och = <-h.challenges:
	case <-time.After(testutil.Slow(3 * time.Second)):
		t.Fatal("no challenge")
	}
	oldTicket := h.ticket(h.starter, out.id, oacc.node, och)

	// the coordinator dies; every survivor runs the election
	m.mu.Lock()
	m.dead[starter.id] = true
	m.mu.Unlock()
	for _, nd := range []*testNode{a, b} {
		nd.cm.mu.Lock()
		room := nd.cm.activeRoom
		room.LastCoordPulse = time.Time{}
		nd.cm.electLocked(room, nd.cm.now())
		nd.cm.unlockAndFlush()
	}
	var lead, other *testNode
	require.Eventually(t, func() bool {
		for _, nd := range []*testNode{a, b} {
			if s, ok := nd.cm.Snapshot(); ok && s.Coordinator == nd.id {
				lead = nd
			}
		}
		return lead != nil
	}, testutil.Slow(8*time.Second), 50*time.Millisecond, "a seated member must take over")
	other = a
	if lead == a {
		other = b
	}
	// the new coordinator holds the seat of the other survivor, which comes back with its own ticket and key
	require.Eventually(t, func() bool { return lead.cm.DoorSeated(h.callID, other.id) }, testutil.Slow(8*time.Second), 50*time.Millisecond,
		"the seats of the last manifest are kept by the new coordinator")
	// an old ticket for the old coordinator's challenge finds none at the new one
	require.NoError(t, out.cm.SetDoorTicket(h.callID, oldTicket))
	time.Sleep(testutil.Slow(700 * time.Millisecond))
	require.False(t, lead.cm.DoorSeated(h.callID, out.id), "an old ticket must not seat at the new coordinator")
}

func TestDoorElectionNeverPicksAnOutsider(t *testing.T) { // B40
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 3)
	starter, a, stranger := nodes[0], nodes[1], nodes[2]
	joinAsStarter(t, h, starter)
	h.seat(t, starter, a)
	require.Eventually(t, func() bool { s, n := heldSeq(a); return s >= 1 && n == 1 }, testutil.Slow(8*time.Second), 50*time.Millisecond)
	h.person(stranger.id, true)
	knockAt(t, h, stranger, starter.id)
	// the stranger is in the call layer's room but no seat: it holds no manifest and is nobody's candidate
	stranger.cm.mu.Lock()
	room := stranger.cm.activeRoom
	alive := map[types.PeerID]bool{stranger.id: true, a.id: true}
	stranger.cm.doorNarrowElectionLocked(room, alive)
	stranger.cm.mu.Unlock()
	require.Empty(t, alive, "without a manifest nobody qualifies: the call stalls rather than hand the door to an outsider")
	a.cm.mu.Lock()
	alive = map[types.PeerID]bool{stranger.id: true, a.id: true}
	a.cm.doorNarrowElectionLocked(a.cm.activeRoom, alive)
	a.cm.mu.Unlock()
	require.Equal(t, map[types.PeerID]bool{a.id: true}, alive, "only a seat of the newest manifest is a candidate")
}

func manifestPayload(t *testing.T, signer interface {
	CreateSignature([]byte) ([]byte, error)
	GetMyPubKey() types.PeerPublicKey
}, callID string, seq uint64) []byte {
	t.Helper()
	mf := door.Manifest{CallID: callID, Seq: seq, Epoch: 1}
	sig := mf.SignWith(signer.CreateSignature)
	pub := signer.GetMyPubKey()
	b, err := json.Marshal(signaling.DoorManifestPayload{Blob: door.Blob(mf.Bytes(), sig), Key: append([]byte{1}, pub[:]...)})
	require.NoError(t, err)
	return b
}

func TestDoorOlderOrForgedManifestIsIgnored(t *testing.T) { // B15
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, a := nodes[0], nodes[1]
	joinAsStarter(t, h, starter)
	h.seat(t, starter, a)
	require.Eventually(t, func() bool { s, _ := heldSeq(a); return s >= 1 }, testutil.Slow(8*time.Second), 50*time.Millisecond)
	before, _ := heldSeq(a)
	take := func(payload []byte, sender types.PeerID) {
		a.cm.mu.Lock()
		defer a.cm.mu.Unlock()
		a.cm.doorTakeManifestLocked(a.cm.activeRoom, &signaling.CallSignalEnvelope{Sender: sender, Payload: payload})
	}
	// an older copy from the real coordinator
	take(manifestPayload(t, starter.cm.signer, h.callID, 0), starter.id)
	if s, _ := heldSeq(a); s != before {
		t.Fatalf("an older manifest changed the held one: %d to %d", before, s)
	}
	// a newer one signed by a member, not by the coordinator
	take(manifestPayload(t, a.cm.signer, h.callID, before+50), starter.id)
	if s, _ := heldSeq(a); s != before {
		t.Fatalf("a manifest whose key is not the coordinator's was taken: %d", s)
	}
	// a newer one with a damaged signature, from the coordinator's own key
	bad := manifestPayload(t, starter.cm.signer, h.callID, before+60)
	var pl signaling.DoorManifestPayload
	require.NoError(t, json.Unmarshal(bad, &pl))
	pl.Blob[len(pl.Blob)-1] ^= 1
	bad, _ = json.Marshal(pl)
	take(bad, starter.id)
	if s, _ := heldSeq(a); s != before {
		t.Fatalf("a manifest with a damaged signature was taken: %d", s)
	}
	// a newer one from the coordinator is taken
	take(manifestPayload(t, starter.cm.signer, h.callID, before+7), starter.id)
	if s, _ := heldSeq(a); s != before+7 {
		t.Fatalf("a newer manifest of the coordinator must be taken: %d", s)
	}
}

func TestDoorNodeWithoutAManifestDoesNotElectItself(t *testing.T) { // B40
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, stranger := nodes[0], nodes[1]
	joinAsStarter(t, h, starter)
	h.person(stranger.id, true)
	knockAt(t, h, stranger, starter.id)
	stranger.cm.mu.Lock()
	room := stranger.cm.activeRoom
	room.LastCoordPulse = time.Time{}
	stranger.cm.electLocked(room, stranger.cm.now())
	lead := room.IsCoordinator
	stranger.cm.unlockAndFlush()
	require.False(t, lead, "a node that is no seat of any manifest must not take over a door")
}

// К1: an asked device that is not the coordinator answers first, with a challenge of its own invention.
func TestDoorEnemyAnswersFirstAndTheKnockerIsStillSeated(t *testing.T) {
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 3)
	starter, knocker, enemy := nodes[0], nodes[1], nodes[2]
	kacc := h.person(knocker.id, true)
	h.person(enemy.id, true)
	joinAsStarter(t, h, starter)
	knockAt(t, h, knocker, enemy.id) // the knocker's first guess of the coordinator is wrong
	joinAsStarter(t, h, enemy)       // the enemy is a device that sits in a room of its own with this call id
	require.NoError(t, knocker.cm.DoorAsk(h.callID, []types.PeerID{enemy.id, starter.id}))
	var fake [16]byte
	copy(fake[:], "enemy-invented!!")
	payload, _ := json.Marshal(signaling.DoorChallengePayload{Peer: knocker.id, Ch: fake[:]})
	knocker.cm.mu.Lock()
	knocker.cm.doorChallengeLocked(knocker.cm.activeRoom, &signaling.CallSignalEnvelope{Sender: enemy.id, Payload: payload})
	knocker.cm.mu.Unlock()
	var got [][16]byte
	for len(got) < 2 {
		select {
		case ch := <-h.challenges:
			got = append(got, ch)
		case <-time.After(testutil.Slow(3 * time.Second)):
			t.Fatalf("the real coordinator did not answer: %d challenges", len(got))
		}
	}
	for _, ch := range got { // the opener signs a ticket for each challenge; the enemy's comes first
		_ = knocker.cm.SetDoorTicket(h.callID, h.ticket(h.starter, knocker.id, kacc.node, ch))
	}
	require.Eventually(t, func() bool { return starter.cm.DoorSeated(h.callID, knocker.id) && memberCount(starter) == 2 },
		testutil.Slow(6*time.Second), 20*time.Millisecond, "the real coordinator takes its ticket whatever the order of the answers")
	require.Eventually(t, func() bool {
		s, ok := knocker.cm.Snapshot()
		return ok && s.Coordinator == starter.id
	}, testutil.Slow(6*time.Second), 20*time.Millisecond, "the coordinator is the device that answered the join, not the first answer")
}
