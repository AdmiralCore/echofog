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
	// the one that is not first in line hears of the ban first: it waits for the successor, and the
	// banned one, which is still its coordinator by name, cannot put it out meanwhile
	b.cm.mu.Lock()
	first := b.cm.activeRoom.VoiceManifest.StandbyCoordinators[0]
	b.cm.mu.Unlock()
	next, waits := b, c
	if first == c.id {
		next, waits = c, b
	}
	kick := func(to types.PeerID) {
		old.cm.mu.Lock()
		if room := old.cm.activeRoom; room != nil {
			old.cm.sendLocked(room, to, signaling.ActionKicked, "go")
		}
		old.cm.unlockAndFlush()
	}
	log.drop(old.id)
	start := time.Now()
	waits.cm.EvictOutsiders("room-1")
	kick(waits.id)
	time.Sleep(200 * time.Millisecond)
	_, still := waits.cm.Snapshot()
	require.True(t, still, "the banned coordinator put a member out")
	next.cm.EvictOutsiders("room-1")
	lead := agreeOn(t, old.id, 3*time.Second, b, c)
	t.Logf("a new coordinator %v after the ban", time.Since(start))

	kick(b.id)
	kick(c.id)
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
	var members []types.PeerID
	require.Eventually(t, func() bool {
		for _, nd := range nodes[2:] {
			if s, in := nd.cm.Snapshot(); in && s.Coordinator == nd.id {
				members = s.Members // read as the takeover left them
				return true
			}
		}
		return false
	}, 8*time.Second, time.Millisecond, "nobody took the call over")
	assert.NotContains(t, members, removed.id, "the takeover kept who was removed")
	agreeOn(t, old.id, 3*time.Second, nodes[2], nodes[3])
}
