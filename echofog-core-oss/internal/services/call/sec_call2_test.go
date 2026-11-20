package call

import (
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
