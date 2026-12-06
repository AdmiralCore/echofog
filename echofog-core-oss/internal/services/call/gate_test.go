package call

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// GROUP-REMOVAL-SECRECY-1: a person removed from the group still holds the invite of the call. The
// coordinator takes them out and does not take them in again, whatever key they bring; the others
// stay, on a key the removed one does not get.
func TestRoom_ARemovedMemberIsEvictedAndCannotComeBack(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 3)
	coord, stays, removed := nodes[0], nodes[1], nodes[2]
	var mu sync.Mutex
	out := map[types.PeerID]bool{}
	coord.cm.SetMemberGate(func(roomID string, p types.PeerID) bool {
		mu.Lock()
		defer mu.Unlock()
		return roomID != "room-1" || !out[p]
	})
	members := func() []types.PeerID { s, _ := coord.cm.Snapshot(); return s.Members }
	coord.cm.EvictOutsiders("room-1")
	require.Len(t, members(), 3, "nobody is taken out of a call they may be in")

	mu.Lock()
	out[removed.id] = true
	mu.Unlock()
	oldKey := append([]byte(nil), coord.cm.activeRoom.RoomKey...)
	coord.cm.EvictOutsiders("room-1")
	require.Eventually(t, func() bool { _, in := removed.cm.Snapshot(); return !in && len(members()) == 2 },
		3*time.Second, 20*time.Millisecond, "the removed member is still in the call")

	require.NoError(t, removed.cm.JoinRoom("room-1", coord.id, oldKey, tree.PeerNodeProfile{UploadKbps: 1000}))
	time.Sleep(1500 * time.Millisecond)
	assert.Len(t, members(), 2, "the removed member came back with the old key")
	assert.Contains(t, members(), stays.id)
	_, in := stays.cm.Snapshot()
	assert.True(t, in)
}
