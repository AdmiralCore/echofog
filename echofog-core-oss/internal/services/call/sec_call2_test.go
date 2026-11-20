package call

import (
	"crypto/rand"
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
	nodes, signers, _ := signedRoom(t, 3)
	member := nodes[1]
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
	delete(h.log.members, bacc.node) // b's account left the group; the call layer has not heard yet
	h.log.mu.Unlock()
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
