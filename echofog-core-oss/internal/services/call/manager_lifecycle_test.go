package call

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/require"
)

// A room lives inside its node: when the node's lifecycle ends, the room's loop ends and the manager
// is out of the call, even when nobody called LeaveRoom (CALLS-STOP-1).
func TestRoomDiesWithItsLifecycle(t *testing.T) {
	id := types.PeerID{9}
	key := make([]byte, 32)
	cm := newCallManager(nil, nil, id)
	life, stop := context.WithCancel(context.Background())
	require.NoError(t, cm.Start(life))
	require.NoError(t, cm.JoinRoom("room-life", id, key, tree.PeerNodeProfile{UploadKbps: 6000}))
	require.Equal(t, 1, cm.RoomsAlive(), "a joined room runs its loop")

	stop()

	require.Eventually(t, func() bool { return cm.RoomsAlive() == 0 }, 5*time.Second, 10*time.Millisecond,
		"the room loop ends with the node")
	_, in := cm.Snapshot()
	require.False(t, in, "the room does not outlive its node")
}

// Stop ends a room even when the node never cancelled its lifecycle explicitly (a manager without a
// node lifecycle: an in-memory call of another layer).
func TestStopEndsTheRoomLoop(t *testing.T) {
	id := types.PeerID{11}
	key := make([]byte, 32)
	cm := newCallManager(nil, nil, id)
	require.NoError(t, cm.JoinRoom("room-stop", id, key, tree.PeerNodeProfile{UploadKbps: 6000}))
	require.NoError(t, cm.Stop())
	require.Eventually(t, func() bool { return cm.RoomsAlive() == 0 }, 5*time.Second, 10*time.Millisecond,
		"Stop leaves the room loop no reason to run")
}

// A node starts again after it stopped in a call: a new lifecycle and a new room work, and the
// rooms of the previous one are gone.
func TestJoinAfterStop(t *testing.T) {
	id := types.PeerID{13}
	key := make([]byte, 32)
	cm := newCallManager(nil, nil, id)
	first, firstStop := context.WithCancel(context.Background())
	require.NoError(t, cm.Start(first))
	require.NoError(t, cm.JoinRoom("room-first", id, key, tree.PeerNodeProfile{UploadKbps: 6000}))
	require.NoError(t, cm.Stop())
	require.Eventually(t, func() bool { return cm.RoomsAlive() == 0 }, 5*time.Second, 10*time.Millisecond)
	firstStop()

	second, secondStop := context.WithCancel(context.Background())
	require.NoError(t, cm.Start(second))
	require.NoError(t, cm.JoinRoom("room-second", id, key, tree.PeerNodeProfile{UploadKbps: 6000}))
	require.Equal(t, 1, cm.RoomsAlive(), "the new room runs, and only it")
	secondStop()
	require.Eventually(t, func() bool { return cm.RoomsAlive() == 0 }, 5*time.Second, 10*time.Millisecond)
	_, in := cm.Snapshot()
	require.False(t, in)
}
