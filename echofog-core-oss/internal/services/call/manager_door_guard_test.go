package call

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/door"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/testutil"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/require"
)

// The guards the specification writes for the door in the call layer (К-/Т-tests of the second acceptance):
// who may answer an ask, who may flood a door manifest, what a removal does to a seat, what a takeover keeps.
// None of them is a test of the happy path, and none of them depends on a name.

func (h *doorHarness) knockerWith(t *testing.T, nodes []*testNode, starter, knocker *testNode) account {
	t.Helper()
	acc := h.person(knocker.id, true)
	knockAt(t, h, knocker, starter.id)
	return acc
}

func challengeEnvelope(t *testing.T, from, about types.PeerID, ch []byte) *signaling.CallSignalEnvelope {
	t.Helper()
	p, err := json.Marshal(signaling.DoorChallengePayload{Peer: about, Ch: ch})
	require.NoError(t, err)
	return &signaling.CallSignalEnvelope{Sender: from, Payload: p}
}

// ---- Т1: the answer to an ask

func TestChallengeFromADeviceThatWasNotAskedIsIgnored(t *testing.T) { // N5a
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 3)
	starter, knocker, stranger := nodes[0], nodes[1], nodes[2]
	h.knockerWith(t, nodes, starter, knocker)
	joinAsStarter(t, h, starter)
	require.NoError(t, knocker.cm.DoorAsk(h.callID, []types.PeerID{starter.id}))
	var ch [16]byte
	copy(ch[:], "from-a-stranger!")
	knocker.cm.mu.Lock()
	knocker.cm.doorChallengeLocked(knocker.cm.activeRoom, challengeEnvelope(t, stranger.id, knocker.id, ch[:]))
	_, taken := knocker.cm.doors.issuer[ch]
	knocker.cm.mu.Unlock()
	require.False(t, taken, "a device that was not asked must not be taken for an issuer")
	select {
	case got := <-h.challenges:
		require.NotEqual(t, ch, got, "the stranger's challenge must not reach the app")
	case <-time.After(testutil.Slow(300 * time.Millisecond)):
	}
}

func TestChallengeThatNamesAnotherPeerIsIgnored(t *testing.T) { // N5b
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 3)
	starter, knocker, other := nodes[0], nodes[1], nodes[2]
	h.knockerWith(t, nodes, starter, knocker)
	knocker.cm.mu.Lock()
	room := knocker.cm.activeRoom
	knocker.cm.doorRoomLocked(room)
	knocker.cm.doors.asked = map[types.PeerID]bool{starter.id: true}
	var ch [16]byte
	copy(ch[:], "for-somebody-else")
	knocker.cm.doorChallengeLocked(room, challengeEnvelope(t, starter.id, other.id, ch[:]))
	_, taken := knocker.cm.doors.issuer[ch]
	knocker.cm.mu.Unlock()
	require.False(t, taken, "an answer that names another peer is not this knocker's")
}

func TestChallengeOfTheWrongLengthIsIgnored(t *testing.T) {
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, knocker := nodes[0], nodes[1]
	h.knockerWith(t, nodes, starter, knocker)
	knocker.cm.mu.Lock()
	room := knocker.cm.activeRoom
	knocker.cm.doorRoomLocked(room)
	knocker.cm.doors.asked = map[types.PeerID]bool{starter.id: true}
	knocker.cm.doorChallengeLocked(room, challengeEnvelope(t, starter.id, knocker.id, []byte("short")))
	n := len(knocker.cm.doors.issuer)
	knocker.cm.mu.Unlock()
	require.Zero(t, n)
}

// ---- Т1: the door manifest

func TestDoorManifestFromAMemberWhoIsNotTheCoordinatorIsNotFlooded(t *testing.T) { // N6a
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 3)
	starter, a, b := nodes[0], nodes[1], nodes[2]
	joinAsStarter(t, h, starter)
	h.seat(t, starter, a)
	h.seat(t, starter, b)
	require.Eventually(t, func() bool { s, _ := heldSeq(a); return s >= 2 }, testutil.Slow(8*time.Second), 50*time.Millisecond)
	before, _ := heldSeq(a)
	// b signs a manifest with a huge seq in its own name; it arrives on the flood path as b's signal
	payload := manifestPayload(t, b.cm.signer, h.callID, before+1000)
	a.cm.mu.Lock()
	relayed := a.cm.applyFloodLocked(a.cm.activeRoom, &signaling.CallSignalEnvelope{
		Action: signaling.ActionDoorManifest, CallID: h.callID, Sender: b.id, Payload: payload}, b.id)
	a.cm.mu.Unlock()
	if s, _ := heldSeq(a); s != before {
		t.Fatalf("a member that is not the coordinator poisoned the held manifest: %d to %d", before, s)
	}
	require.False(t, relayed, "and it is not relayed on")
}

// otherDoorID is a valid door id that differs from id in its last digit (N6e). Replacing the last digit by a fixed one made "another"
// call equal to the real one one time in sixteen.
func otherDoorID(id string) string {
	last := byte('0')
	if id[len(id)-1] == last {
		last = '1'
	}
	return id[:len(id)-1] + string(last)
}

func TestOtherDoorIDDiffersForEveryLastDigit(t *testing.T) {
	for _, c := range "0123456789abcdef" {
		id := door.IDPrefix + strings.Repeat("a", 63) + string(c)
		other := otherDoorID(id)
		require.NotEqual(t, id, other, "last digit %c", c)
		require.True(t, door.ValidID(other), "the other id is a valid door id")
	}
}

func TestDoorManifestOfAnotherCallIsNotTaken(t *testing.T) { // N6e
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, a := nodes[0], nodes[1]
	joinAsStarter(t, h, starter)
	h.seat(t, starter, a)
	require.Eventually(t, func() bool { s, _ := heldSeq(a); return s >= 1 }, testutil.Slow(8*time.Second), 50*time.Millisecond)
	before, _ := heldSeq(a)
	payload := manifestPayload(t, starter.cm.signer, otherDoorID(h.callID), before+5) // the coordinator's own key, another call
	a.cm.mu.Lock()
	a.cm.doorTakeManifestLocked(a.cm.activeRoom, &signaling.CallSignalEnvelope{Sender: starter.id, Payload: payload})
	a.cm.mu.Unlock()
	if s, _ := heldSeq(a); s != before {
		t.Fatalf("a manifest of another call was taken: %d", s)
	}
}

// ---- Т1: a failed lookup of the account opens nothing

func TestJoinIsRefusedWhenTheAccountOfTheDeviceIsUnknown(t *testing.T) { // P9c
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, knocker := nodes[0], nodes[1]
	kacc := h.knockerWith(t, nodes, starter, knocker)
	joinAsStarter(t, h, starter)
	require.NoError(t, knocker.cm.DoorAsk(h.callID, []types.PeerID{starter.id}))
	ch := <-h.challenges
	tk := h.ticket(h.starter, knocker.id, kacc.node, ch)
	h.mu.Lock()
	delete(h.node, knocker.id) // the app can no longer say whose device this is
	h.mu.Unlock()
	require.NoError(t, knocker.cm.SetDoorTicket(h.callID, tk))
	time.Sleep(testutil.Slow(600 * time.Millisecond))
	require.False(t, starter.cm.DoorSeated(h.callID, knocker.id), "no account, no seat")
	require.Equal(t, 1, memberCount(starter))
}

// ---- Т2: what a removal does to a seat

func (h *doorHarness) seated(t *testing.T) (starter, knocker *testNode, kacc account) {
	t.Helper()
	_, nodes := doorRoom(t, h, 2)
	starter, knocker = nodes[0], nodes[1]
	joinAsStarter(t, h, starter)
	kacc = h.seat(t, starter, knocker)
	return
}

func sigKey(nd *testNode, of types.PeerID) []byte {
	nd.cm.mu.Lock()
	defer nd.cm.mu.Unlock()
	return append([]byte(nil), nd.cm.activeRoom.memberSK[of]...)
}

func joinAgain(t *testing.T, starter *testNode, knocker *testNode, kacc account, sk []byte) (bool, string) {
	t.Helper()
	starter.cm.mu.Lock()
	defer starter.cm.mu.Unlock()
	d := starter.cm.doors.door
	require.NotNil(t, d)
	starter.cm.doors.door.InjectClockStepForTest(3 * time.Second) // past the 2 s of one ticket join per peer
	return d.Join(door.Peer(knocker.id), door.Node(kacc.node), nil, sk, "")
}

func TestAKickGivesNoReturnGrace(t *testing.T) { // P6c2
	h := newDoorHarness(t)
	starter, knocker, kacc := h.seated(t)
	sk := sigKey(starter, knocker.id)
	require.NotEmpty(t, sk)
	starter.cm.mu.Lock()
	starter.cm.removeMemberLocked(starter.cm.activeRoom, knocker.id, "kicked")
	starter.cm.mu.Unlock()
	if ok, _ := joinAgain(t, starter, knocker, kacc, sk); ok {
		t.Fatal("a kicked member needs a ticket again: a kick leaves no grace")
	}
}

func TestLeavingGivesNoReturnGraceAndSilenceDoes(t *testing.T) { // S1
	h := newDoorHarness(t)
	starter, knocker, kacc := h.seated(t)
	sk := sigKey(starter, knocker.id)
	starter.cm.mu.Lock()
	starter.cm.removeMemberLocked(starter.cm.activeRoom, knocker.id, "left")
	starter.cm.mu.Unlock()
	if ok, _ := joinAgain(t, starter, knocker, kacc, sk); ok {
		t.Fatal("leaving is not silence: a new knock is needed")
	}
	h2 := newDoorHarness(t)
	starter2, knocker2, kacc2 := h2.seated(t)
	sk2 := sigKey(starter2, knocker2.id)
	starter2.cm.mu.Lock()
	starter2.cm.removeMemberLocked(starter2.cm.activeRoom, knocker2.id, "timeout")
	starter2.cm.mu.Unlock()
	if ok, why := joinAgain(t, starter2, knocker2, kacc2, sk2); !ok {
		t.Fatalf("a timeout is silence, not leaving: the same member returns inside the grace without a ticket (%s)", why)
	}
}

func TestReturnWithAnotherKeyInsideTheGraceIsRefused(t *testing.T) { // P7b
	h := newDoorHarness(t)
	starter, knocker, kacc := h.seated(t)
	starter.cm.mu.Lock()
	starter.cm.removeMemberLocked(starter.cm.activeRoom, knocker.id, "timeout")
	starter.cm.mu.Unlock()
	if ok, _ := joinAgain(t, starter, knocker, kacc, []byte("a key the member never had")); ok {
		t.Fatal("the grace belongs to the key the seat was given with")
	}
}

// ---- Т2: what a takeover keeps

func (h *doorHarness) trio(t *testing.T) (starter, a, b *testNode) {
	t.Helper()
	_, nodes := doorRoom(t, h, 3)
	starter, a, b = nodes[0], nodes[1], nodes[2]
	joinAsStarter(t, h, starter)
	h.seat(t, starter, a)
	h.seat(t, starter, b)
	require.Eventually(t, func() bool { s, n := heldSeq(a); return s >= 2 && n == 2 }, testutil.Slow(8*time.Second), 50*time.Millisecond)
	return
}

func takeOver(nd *testNode) {
	nd.cm.mu.Lock()
	nd.cm.becomeCoordinatorLocked(nd.cm.activeRoom, nd.cm.now())
	nd.cm.mu.Unlock()
}

func TestATakeoverRestoresTheSeatsOfTheLastManifest(t *testing.T) { // N6f
	h := newDoorHarness(t)
	starter, a, b := h.trio(t)
	// b is not among the members this node still sees (its link is down), but the manifest lists its seat
	a.cm.mu.Lock()
	delete(a.cm.activeRoom.ConnectedPeers, b.id)
	a.cm.mu.Unlock()
	_ = starter
	takeOver(a)
	require.True(t, a.cm.DoorSeated(h.callID, b.id), "only the manifest can say that b holds a seat: the new coordinator restores it")
}

func TestATakeoverDoesNotBringBackWhoTheJournalNames(t *testing.T) { // N6h
	h := newDoorHarness(t)
	_, a, b := h.trio(t)
	a.cm.mu.Lock()
	room := a.cm.activeRoom
	held := *a.cm.doors.held
	held.Removed = append(held.Removed, door.Entry{Peer: door.Peer(b.id), Extra: []byte{0, 5}}) // b was kicked 5 s ago
	a.cm.doors.held = &held
	_, bStillHere := room.ConnectedPeers[b.id] // the old tree still lists it: a stale view
	a.cm.mu.Unlock()
	require.True(t, bStillHere)
	takeOver(a)
	require.False(t, a.cm.DoorSeated(h.callID, b.id), "a peer in the journal of the newest manifest is not adopted back")
}

func TestAnElectionDropsWhoTheJournalNames(t *testing.T) { // N6l
	h := newDoorHarness(t)
	_, a, b := h.trio(t)
	a.cm.mu.Lock()
	held := *a.cm.doors.held
	held.Removed = append(held.Removed, door.Entry{Peer: door.Peer(b.id), Extra: []byte{0, 5}})
	a.cm.doors.held = &held
	alive := map[types.PeerID]bool{a.id: true, b.id: true}
	a.cm.doorNarrowElectionLocked(a.cm.activeRoom, alive)
	a.cm.mu.Unlock()
	require.Equal(t, map[types.PeerID]bool{a.id: true}, alive, "a kicked peer is not a candidate even if a stale seat list names it")
}

func TestANodeWithoutTheGroupLogDoesNotElectItself(t *testing.T) { // N6j
	h := newDoorHarness(t)
	_, a, _ := h.trio(t)
	h.log.mu.Lock()
	h.log.has = false
	h.log.mu.Unlock()
	a.cm.mu.Lock()
	alive := map[types.PeerID]bool{a.id: true}
	a.cm.doorNarrowElectionLocked(a.cm.activeRoom, alive)
	a.cm.mu.Unlock()
	require.Empty(t, alive, "without a copy of the group log a node may not lead a call with a door")
}

func TestATakeoverMovesTheEpochOn(t *testing.T) { // B15
	h := newDoorHarness(t)
	_, a, _ := h.trio(t)
	a.cm.mu.Lock()
	before := a.cm.activeRoom.Epoch
	a.cm.mu.Unlock()
	takeOver(a)
	a.cm.mu.Lock()
	after := a.cm.activeRoom.Epoch
	a.cm.mu.Unlock()
	require.Greater(t, after, before, "a new coordinator brings a new epoch, and so a new key")
}

// ---- К3: the election filter on three nodes that hold different manifests

func TestSurvivorsWithDifferentManifestsNeverElectAnOutsider(t *testing.T) { // К3
	h := newDoorHarness(t)
	_, a, b := h.trio(t)
	// a holds the newest manifest; b holds an older one that does not list a
	a.cm.mu.Lock()
	newest := *a.cm.doors.held
	a.cm.mu.Unlock()
	b.cm.mu.Lock()
	older := newest
	older.Seq--
	older.Seats = []door.Entry{{Peer: door.Peer(b.id), Extra: make([]byte, 8)}}
	b.cm.doors.held = &older
	aliveB := map[types.PeerID]bool{a.id: true, b.id: true}
	b.cm.doorNarrowElectionLocked(b.cm.activeRoom, aliveB)
	b.cm.mu.Unlock()
	a.cm.mu.Lock()
	aliveA := map[types.PeerID]bool{a.id: true, b.id: true}
	a.cm.doorNarrowElectionLocked(a.cm.activeRoom, aliveA)
	a.cm.mu.Unlock()
	// the two views may differ (the residual risk the specification records), but neither contains a peer that
	// is in no manifest it holds
	require.Equal(t, map[types.PeerID]bool{b.id: true}, aliveB)
	require.Equal(t, map[types.PeerID]bool{a.id: true, b.id: true}, aliveA)
}

// ---- B29, B37: who is in the tree, and what door_v is worth

func TestAnUnseatedKnockerIsNotInTheVoiceTree(t *testing.T) { // B29
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 3)
	starter, seated, outside := nodes[0], nodes[1], nodes[2]
	joinAsStarter(t, h, starter)
	h.seat(t, starter, seated)
	h.person(outside.id, true)
	knockAt(t, h, outside, starter.id)
	time.Sleep(testutil.Slow(400 * time.Millisecond))
	starter.cm.mu.Lock()
	vm := starter.cm.activeRoom.VoiceManifest
	_, outIn := vm.ParentMap[outside.id]
	_, seatIn := vm.ParentMap[seated.id]
	starter.cm.mu.Unlock()
	require.True(t, seatIn, "a seated member is placed in the tree")
	require.False(t, outIn, "somebody who knocked and was not let in has no place in the tree and serves no media")
}

func TestDoorVInAJoinGivesNoRight(t *testing.T) { // B37
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, knocker := nodes[0], nodes[1]
	h.person(knocker.id, true)
	joinAsStarter(t, h, starter)
	knockAt(t, h, knocker, starter.id)
	knocker.cm.mu.Lock()
	room := knocker.cm.activeRoom
	pl := knocker.cm.joinPayloadLocked(room)
	require.Equal(t, 1, pl.DoorV, "this node claims door support")
	pl.Ticket = nil
	knocker.cm.sendLocked(room, starter.id, signaling.ActionJoin, pl) // straight past the hold: a modified client
	knocker.cm.mu.Unlock()
	time.Sleep(testutil.Slow(500 * time.Millisecond))
	require.Equal(t, 1, memberCount(starter))
	require.False(t, starter.cm.DoorSeated(h.callID, knocker.id), "the version a peer claims is no ticket")
}
