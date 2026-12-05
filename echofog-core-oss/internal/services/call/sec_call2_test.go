package call

import (
	"crypto/rand"
	"fmt"
	"github.com/echofog/echofog-core/internal/services/call/media"
	"time"

	"github.com/echofog/echofog-core/internal/testutil"
	"github.com/stretchr/testify/require"
	"testing"

	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
)

// SEC-CALL-2: a room_sync names its sender the coordinator. A peer with a session and the call ID but no place in
// the call (an invite holder that never joined, a member that left) must not take the call's lead by announcing a
// higher epoch: a signature proves who sent it, not that the sender belongs to the call.
func TestNonMemberRoomSyncAtAHigherEpochIsRefused(t *testing.T) {
	nodes, _, _ := signedRoom(t, 3)
	member := nodes[1].cm
	coordinator := nodes[0].id

	strangerSigner := newTestSigner()
	stranger := strangerSigner.id()
	member.mu.RLock()
	epoch := member.activeRoom.Epoch
	member.mu.RUnlock()

	sendSigned(t, member, strangerSigner, stranger, signaling.ActionRoomSync, epoch+1, forgedRoomSync(stranger, epoch+1, nodes[1].id))

	member.mu.RLock()
	defer member.mu.RUnlock()
	room := member.activeRoom
	assert.Equal(t, coordinator, room.Coordinator, "a stranger's room_sync made it the coordinator")
	assert.Equal(t, epoch, room.Epoch, "a stranger's room_sync moved the epoch")
	if mf := room.VoiceManifest; assert.NotNil(t, mf) {
		assert.Equal(t, coordinator, mf.Coordinator, "a stranger's manifest replaced the room's")
	}
}

// forgedRoomSync builds the room_sync a stranger would send: itself as the coordinator, the victim under it.
func forgedRoomSync(sender types.PeerID, epoch uint64, victim types.PeerID) signaling.RoomSyncPayload {
	return signaling.RoomSyncPayload{Voice: &tree.TreeManifest{
		CallID:      "room-1",
		Epoch:       epoch,
		Coordinator: sender,
		ParentMap:   map[types.PeerID]tree.ParentAssignment{victim: {PrimaryParent: sender}},
		ChildrenMap: map[types.PeerID][]types.PeerID{sender: {victim}},
		Profiles:    map[types.PeerID]tree.PeerNodeProfile{sender: {UploadKbps: 40000}, victim: {UploadKbps: 40000}},
	}}
}

func roomEpoch(nd *testNode) (types.PeerID, uint64) {
	nd.cm.mu.RLock()
	defer nd.cm.mu.RUnlock()
	return nd.cm.activeRoom.Coordinator, nd.cm.activeRoom.Epoch
}

// A member that left is out of the call: its room_sync at a higher epoch is refused like a stranger's.
func TestLeftMemberRoomSyncAtAHigherEpochIsRefused(t *testing.T) {
	nodes, signers, _ := signedRoom(t, 3)
	gone := nodes[2]
	require.NoError(t, gone.cm.LeaveRoom())
	member := nodes[1]
	require.Eventually(t, func() bool {
		member.cm.mu.RLock()
		defer member.cm.mu.RUnlock()
		mf := member.cm.activeRoom.VoiceManifest
		_, still := mf.Profiles[gone.id]
		return mf != nil && !still
	}, 5*time.Second, 20*time.Millisecond, "the member that left is still in the manifest")

	_, epoch := roomEpoch(member)
	sendSigned(t, member.cm, signers[2], gone.id, signaling.ActionRoomSync, epoch+1, forgedRoomSync(gone.id, epoch+1, member.id))
	coord, now := roomEpoch(member)
	assert.Equal(t, nodes[0].id, coord, "a member that left took the lead back with a room_sync")
	assert.Equal(t, epoch, now)
}

// The call's own coordinator is not a stranger: its room_sync at a higher epoch is taken.
func TestCoordinatorRoomSyncAtAHigherEpochIsTaken(t *testing.T) {
	nodes, signers, _ := signedRoom(t, 3)
	member := nodes[1]
	_, epoch := roomEpoch(member)
	member.cm.mu.RLock()
	mf := *member.cm.activeRoom.VoiceManifest
	member.cm.mu.RUnlock()
	mf.Epoch = epoch + 1
	sendSigned(t, member.cm, signers[0], nodes[0].id, signaling.ActionRoomSync, epoch+1, signaling.RoomSyncPayload{Voice: &mf})
	coord, now := roomEpoch(member)
	assert.Equal(t, nodes[0].id, coord)
	assert.Equal(t, epoch+1, now, "the coordinator's room_sync was not taken")
}

// A member of the call that claims the lead with an epoch far ahead of ours is refused: one signal would put the
// lead out of everybody's reach. A claim within the bound is taken (a takeover the others did not hear yet).
func TestRoomSyncFarAheadIsRefused(t *testing.T) {
	nodes, signers, m := signedRoom(t, 3)
	holdTicks(t, m, nodes...)
	member := nodes[1]
	silentFor(member, time.Minute) // a claim is judged at all only with our coordinator silent (SEC-CALL-3)
	_, epoch := roomEpoch(member)
	far := epoch + maxEpochLead + 1
	sendSigned(t, member.cm, signers[2], nodes[2].id, signaling.ActionRoomSync, far, forgedRoomSync(nodes[2].id, far, member.id))
	coord, now := roomEpoch(member)
	assert.Equal(t, nodes[0].id, coord, "a room_sync far ahead took the lead")
	assert.Equal(t, epoch, now)

	near := epoch + maxEpochLead
	sendSigned(t, member.cm, signers[2], nodes[2].id, signaling.ActionRoomSync, near, forgedRoomSync(nodes[2].id, near, member.id))
	coord, now = roomEpoch(member)
	assert.Equal(t, nodes[2].id, coord, "a member's takeover within the bound was refused")
	assert.Equal(t, near, now)
}

// In a call with a door, a seat whose account the group log no longer lets speak may not take the lead with a
// room_sync, although the call layer has not dropped it yet.
func TestDoorRoomSyncFromAnAccountTheLogDropsIsRefused(t *testing.T) {
	h := newDoorHarness(t)
	m, nodes := doorRoom(t, h, 3)
	starter, a, b := nodes[0], nodes[1], nodes[2]
	joinAsStarter(t, h, starter)
	h.seat(t, starter, a)
	bacc := h.seat(t, starter, b)
	require.Eventually(t, func() bool {
		a.cm.mu.RLock()
		defer a.cm.mu.RUnlock()
		mf := a.cm.activeRoom.VoiceManifest
		if mf == nil {
			return false
		}
		_, in := mf.Profiles[b.id]
		return in && a.cm.activeRoom.joined
	}, testutil.Slow(5*time.Second), 20*time.Millisecond, "b is not in a's manifest")

	h.log.mu.Lock()
	delete(h.log.members, bacc.node) // b's account left the group; the call layer has not heard yet
	h.log.mu.Unlock()
	holdTicks(t, m, nodes...)
	silentFor(a, time.Minute)
	bs := b.cm.signer.(*testSigner)
	_, epoch := roomEpoch(a)
	env, err := signaling.EncodeSignedSignal(bs, signaling.ActionRoomSync, h.callID, b.id, epoch+1, forgedDoorSync(h.callID, b.id, epoch+1, a.id))
	require.NoError(t, err)
	require.NoError(t, a.cm.handleIncomingSignaling(env, b.id))
	coord, now := roomEpoch(a)
	assert.Equal(t, starter.id, coord, "an account the log dropped took the lead with a room_sync")
	assert.Equal(t, epoch, now)

	// the same claim from an account the log lets speak is taken: it is the log that refused it above
	h.log.mu.Lock()
	h.log.members[bacc.node] = true
	h.log.mu.Unlock()
	env, err = signaling.EncodeSignedSignal(bs, signaling.ActionRoomSync, h.callID, b.id, epoch+2, forgedDoorSync(h.callID, b.id, epoch+2, a.id))
	require.NoError(t, err)
	require.NoError(t, a.cm.handleIncomingSignaling(env, b.id))
	coord, _ = roomEpoch(a)
	assert.Equal(t, b.id, coord, "a seated member of the group could not take the lead")
}

func forgedDoorSync(callID string, sender types.PeerID, epoch uint64, victim types.PeerID) signaling.RoomSyncPayload {
	rs := forgedRoomSync(sender, epoch, victim)
	rs.Voice.CallID = callID
	return rs
}

// A member that sent no key exchange key (an older build, or a client that leaves it out on purpose) must not send the
// whole call back to the room key, which every invite holder can derive: the others move to a fresh key, and that
// member is left without it, as in a stage (stage.md §6.3).
func TestMemberWithoutKXDoesNotSendTheCallBackToTheRoomKey(t *testing.T) {
	m := newMesh()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	d := media.NewMediaDispatcher(types.PeerID{}, nil, nil, nil)
	require.NoError(t, d.SetRoomKey(key))
	roomID := d.SendKeyID()
	nodes := make([]*testNode, 3)
	for i := range nodes {
		s := newTestSigner()
		cm := newCallManager(meshPort{m, s.id()}, s, s.id())
		log := &mediaLog{units: make(map[string]map[uint32]bool)}
		cm.OnMedia = log.tap
		nodes[i] = &testNode{cm: cm, id: s.id(), log: log}
		m.mu.Lock()
		m.nodes[s.id()] = cm
		m.mu.Unlock()
	}
	nodes[2].cm.olderNode = true // announces no key exchange key
	for _, nd := range nodes {
		require.NoError(t, nd.cm.JoinRoom("room-1", nodes[0].id, key, tree.PeerNodeProfile{UploadKbps: 40000, MaxRelayChildren: 2}))
	}
	t.Cleanup(func() {
		for _, nd := range nodes {
			_ = nd.cm.LeaveRoom()
		}
	})
	require.Eventually(t, func() bool { return roomConverged(nodes, nil) }, 5*time.Second, 20*time.Millisecond)
	require.Eventually(t, func() bool {
		nodes[0].cm.mu.RLock()
		defer nodes[0].cm.mu.RUnlock()
		return nodes[0].cm.activeRoom.keyEpoch > 0
	}, testutil.Slow(kxWait+5*time.Second), 50*time.Millisecond, "the coordinator never handed out a key")
	require.Eventually(t, func() bool {
		ids := sendKeyIDs(nodes[:2], nil)
		return len(ids) == 1 && ids[roomID] == 0
	}, testutil.Slow(5*time.Second), 50*time.Millisecond, "the members went back to the room key: %v", sendKeyIDs(nodes, nil))
}

// A member cannot make the coordinator hold any number of streams: past maxStreamsPerMember a registration is dropped
// and counted, and the member stays in the call.
func TestCoordinatorBoundsStreamsPerMember(t *testing.T) {
	nodes, signers, _ := signedRoom(t, 2)
	coord := nodes[0].cm
	for i := 0; i < maxStreamsPerMember+3; i++ {
		sendSigned(t, coord, signers[1], nodes[1].id, signaling.ActionStreamRegister, 1, signaling.StreamAnnouncePayload{
			StreamID: fmt.Sprintf("s%d", i), Broadcaster: nodes[1].id, MediaType: "screen", BitrateKbps: 1000,
			Profile: tree.PeerNodeProfile{UploadKbps: 40000}})
	}
	coord.mu.RLock()
	n := len(coord.activeRoom.StreamEngine.Snapshot())
	_, member := coord.activeRoom.ConnectedPeers[nodes[1].id]
	coord.mu.RUnlock()
	assert.Equal(t, maxStreamsPerMember, n, "a member registered streams past the bound")
	assert.Equal(t, uint64(3), coord.BoundDrops(), "the drops were not counted")
	assert.True(t, member, "a member past the bound was disconnected")
}

// A member keeps at most maxStreamsPerMember announcements of one broadcaster, whatever the coordinator floods.
func TestMemberBoundsAnnouncesPerBroadcaster(t *testing.T) {
	nodes, signers, _ := signedRoom(t, 3)
	member := nodes[1].cm
	_, epoch := roomEpoch(nodes[1])
	for i := 0; i < maxStreamsPerMember+2; i++ {
		env, err := signaling.EncodeSignedSignal(signers[0], signaling.ActionStreamAnnounce, "room-1", nodes[0].id, epoch,
			signaling.StreamAnnouncePayload{StreamID: fmt.Sprintf("a%d", i), Broadcaster: nodes[2].id, MediaType: "camera"})
		require.NoError(t, err)
		require.NoError(t, member.handleIncomingSignaling(env, nodes[0].id))
	}
	member.mu.RLock()
	n := 0
	for _, ann := range member.activeRoom.announces {
		if ann.Broadcaster == nodes[2].id {
			n++
		}
	}
	member.mu.RUnlock()
	assert.Equal(t, maxStreamsPerMember, n, "a member kept announcements past the bound")
	assert.Equal(t, uint64(2), member.BoundDrops())
}

// A call without a door admits at most maxCallMembers: the next join is dropped and counted.
func TestCoordinatorBoundsMembersOfACallWithoutADoor(t *testing.T) {
	nodes, _, m := signedRoom(t, 1)
	coord := nodes[0].cm
	// those who ask here send no heartbeats: a ticking coordinator would drop the first of them for
	// silence while the last are still joining
	holdTicks(t, m, nodes[0])
	coord.mu.RLock()
	roomKey := append([]byte(nil), coord.activeRoom.RoomKey...)
	coord.mu.RUnlock()
	for i := 0; i < maxCallMembers+2; i++ {
		s := newTestSigner()
		kx := make([]byte, 32)
		_, _ = rand.Read(kx)
		sendSigned(t, coord, s, s.id(), signaling.ActionJoin, 1, signaling.JoinPayload{
			Profile: tree.PeerNodeProfile{UploadKbps: 4000}, KX: kx, Proof: signaling.JoinProof(roomKey, "room-1", s.id())})
	}
	coord.mu.RLock()
	n := len(coord.activeRoom.ConnectedPeers)
	coord.mu.RUnlock()
	assert.Equal(t, maxCallMembers, n, "a call without a door admitted members past the bound")
	assert.Equal(t, uint64(3), coord.BoundDrops()) // the coordinator is a member too: 64 seats, 66 asked, 63 taken
}

// A member that joins after the first rotation, when the others no longer open the room key, gets the key the room
// speaks and sends with it at once: waiting the switch delay on the room key would leave its first words unheard.
func TestLateJoinerSpeaksTheRoomsKeyAtOnce(t *testing.T) {
	m := newMesh()
	nodes, key := newRoom(t, m, 2)
	keyed := func(nd *testNode) bool {
		nd.cm.mu.RLock()
		defer nd.cm.mu.RUnlock()
		return nd.cm.activeRoom != nil && nd.cm.activeRoom.keyEpoch > 0
	}
	require.Eventually(t, func() bool { return keyed(nodes[0]) && keyed(nodes[1]) }, testutil.Slow(5*time.Second), 20*time.Millisecond)
	time.Sleep(media.RoomKeyGrace + time.Second) // the others open the room key no more

	s := newTestSigner()
	cm := newCallManager(meshPort{m, s.id()}, s, s.id())
	late := &testNode{cm: cm, id: s.id(), log: &mediaLog{units: make(map[string]map[uint32]bool)}}
	m.mu.Lock()
	m.nodes[s.id()] = cm
	m.mu.Unlock()
	require.NoError(t, cm.JoinRoom("room-1", nodes[0].id, key, tree.PeerNodeProfile{UploadKbps: 40000, MaxRelayChildren: 2}))
	t.Cleanup(func() { _ = cm.LeaveRoom() })
	d := media.NewMediaDispatcher(types.PeerID{}, nil, nil, nil)
	require.NoError(t, d.SetRoomKey(key))
	roomID := d.SendKeyID()
	require.Eventually(t, func() bool { return keyed(late) }, testutil.Slow(5*time.Second), 2*time.Millisecond, "the late joiner got no key")
	assert.NotEqual(t, roomID, late.cm.dispatcher().SendKeyID(), "the late joiner sends under the room key the others no longer open")
}

// The lead is claimed by more than room_sync: an election, a tree manifest and a coordinator heartbeat name their
// sender the coordinator too. A member that claims it with an epoch far ahead is refused by each of them, or the bound on
// room_sync would only move the attack to another signal.
func TestLeadClaimsFarAheadAreRefusedOnEverySignal(t *testing.T) {
	nodes, signers, m := signedRoom(t, 3)
	holdTicks(t, m, nodes...)
	member := nodes[1]
	silentFor(member, time.Minute)
	claimant, cs := nodes[2].id, signers[2]
	_, epoch := roomEpoch(member)
	far := epoch + maxEpochLead + 1
	send := func(a signaling.SignalAction, e uint64, payload any) {
		env, err := signaling.EncodeSignedSignal(cs, a, "room-1", claimant, e, payload)
		require.NoError(t, err)
		require.NoError(t, member.cm.handleIncomingSignaling(env, claimant))
	}
	send(signaling.ActionCoordinatorElection, far, claimant)
	send(signaling.ActionTreeManifest, far+1, tree.BuildVoiceTopology("room-1", far+1, claimant, nil))
	send(signaling.ActionCoordinatorHeartbeat, far+2, signaling.CoordinatorHeartbeatPayload{})
	coord, now := roomEpoch(member)
	assert.Equal(t, nodes[0].id, coord, "a claim far ahead took the lead")
	assert.Equal(t, epoch, now)

	// within the bound an election of a member is taken: it is the bound that refused the claims above
	send(signaling.ActionCoordinatorElection, epoch+1, claimant)
	coord, _ = roomEpoch(member)
	assert.Equal(t, claimant, coord, "a member's election within the bound was refused")
}

// In a call with a door an account the group log no longer lets speak cannot take the lead by an election either.
func TestDoorElectionFromAnAccountTheLogDropsIsRefused(t *testing.T) {
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 3)
	starter, a, b := nodes[0], nodes[1], nodes[2]
	joinAsStarter(t, h, starter)
	h.seat(t, starter, a)
	bacc := h.seat(t, starter, b)
	require.Eventually(t, func() bool {
		a.cm.mu.RLock()
		defer a.cm.mu.RUnlock()
		mf := a.cm.activeRoom.VoiceManifest
		if mf == nil {
			return false
		}
		_, in := mf.Profiles[b.id]
		return in && a.cm.activeRoom.joined
	}, testutil.Slow(5*time.Second), 20*time.Millisecond, "b is not in a's manifest")
	h.log.mu.Lock()
	delete(h.log.members, bacc.node)
	h.log.mu.Unlock()
	bs := b.cm.signer.(*testSigner)
	_, epoch := roomEpoch(a)
	env, err := signaling.EncodeSignedSignal(bs, signaling.ActionCoordinatorElection, h.callID, b.id, epoch+1, b.id)
	require.NoError(t, err)
	require.NoError(t, a.cm.handleIncomingSignaling(env, b.id))
	coord, now := roomEpoch(a)
	assert.Equal(t, starter.id, coord, "an account the log dropped took the lead by an election")
	assert.Equal(t, epoch, now)
}

// The coordinator a member follows is not judged again by the member's replica of the group log, which may lag behind
// the seats: its room_sync (an answer to a sync request, say) is taken.
func TestDoorOwnCoordinatorIsNotJudgedByALaggingLog(t *testing.T) {
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, a := nodes[0], nodes[1]
	joinAsStarter(t, h, starter)
	h.seat(t, starter, a)
	require.Eventually(t, func() bool {
		a.cm.mu.RLock()
		defer a.cm.mu.RUnlock()
		return a.cm.activeRoom.VoiceManifest != nil && a.cm.activeRoom.joined
	}, testutil.Slow(5*time.Second), 20*time.Millisecond)
	h.log.mu.Lock()
	delete(h.log.members, h.starter.node) // a's replica does not show the starter's right yet
	h.log.mu.Unlock()
	a.cm.mu.RLock()
	mf := *a.cm.activeRoom.VoiceManifest
	epoch := a.cm.activeRoom.Epoch
	a.cm.mu.RUnlock()
	mf.Epoch = epoch + 1
	env, err := signaling.EncodeSignedSignal(starter.cm.signer.(*testSigner), signaling.ActionRoomSync, h.callID, starter.id, epoch+1,
		signaling.RoomSyncPayload{Voice: &mf})
	require.NoError(t, err)
	require.NoError(t, a.cm.handleIncomingSignaling(env, starter.id))
	_, now := roomEpoch(a)
	assert.Equal(t, epoch+1, now, "the member refused its own coordinator's room_sync on a lagging log")
}
