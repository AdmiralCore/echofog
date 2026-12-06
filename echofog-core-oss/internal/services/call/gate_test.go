package call

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/signaling"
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
	}, nil)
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

// removedFrom answers as a node whose group log has dropped the given peers.
type removedFrom struct {
	mu  sync.Mutex
	out map[types.PeerID]bool
}

func (r *removedFrom) drop(p types.PeerID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.out == nil {
		r.out = map[types.PeerID]bool{}
	}
	r.out[p] = true
}

func (r *removedFrom) set(cm *CallManager) {
	gone := func(_ string, p types.PeerID) bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.out[p]
	}
	cm.SetMemberGate(func(room string, p types.PeerID) bool { return !gone(room, p) }, gone)
}

// agreeOn waits until the nodes follow one coordinator that is not "not", and returns it.
func agreeOn(t *testing.T, not types.PeerID, within time.Duration, nodes ...*testNode) types.PeerID {
	t.Helper()
	var lead types.PeerID
	require.Eventually(t, func() bool {
		lead = types.PeerID{}
		for _, nd := range nodes {
			s, in := nd.cm.Snapshot()
			if !in || s.Coordinator == not || (lead != types.PeerID{} && s.Coordinator != lead) || len(s.Members) != len(nodes) {
				return false
			}
			lead = s.Coordinator
		}
		return true
	}, within, 20*time.Millisecond, "the call did not go on under a new coordinator")
	return lead
}

// GROUP-REMOVAL-TAILS: the coordinator is banned. Those who know it stop hearing it and go on under a
// successor without waiting for silence; it can neither take the lead back nor put anybody out.
func TestRoom_ABannedCoordinatorIsReplacedAndNotObeyed(t *testing.T) {
	m := newMesh()
	log := &removedFrom{}
	nodes, _ := newRoomWith(t, m, 3, func(_ int, cm *CallManager) { log.set(cm) })
	old, b, c := nodes[0], nodes[1], nodes[2]
	log.drop(old.id)
	start := time.Now()
	b.cm.EvictOutsiders("room-1")
	c.cm.EvictOutsiders("room-1")
	lead := agreeOn(t, old.id, 3*time.Second, b, c)
	t.Logf("a new coordinator %v after the ban", time.Since(start))

	for _, nd := range []*testNode{b, c} {
		old.cm.mu.Lock()
		room := old.cm.activeRoom
		if room != nil {
			old.cm.sendLocked(room, nd.id, signaling.ActionKicked, "go")
		}
		old.cm.unlockAndFlush()
	}
	time.Sleep(1500 * time.Millisecond) // it goes on sending heartbeats meanwhile
	assert.Equal(t, lead, agreeOn(t, old.id, time.Second, b, c))
}

// A coordinator that takes over reads the group at once: who was removed before is put out without
// waiting for another change of the group, and is not elected.
func TestRoom_ATakeoverPutsOutTheRemovedAtOnce(t *testing.T) {
	m := newMesh()
	log := &removedFrom{}
	nodes, _ := newRoomWith(t, m, 4, func(_ int, cm *CallManager) { log.set(cm) })
	old, removed := nodes[0], nodes[1]
	log.drop(removed.id)
	require.NoError(t, old.cm.LeaveRoom())
	lead := agreeOn(t, old.id, 8*time.Second, nodes[2], nodes[3])
	assert.NotEqual(t, removed.id, lead)
}
