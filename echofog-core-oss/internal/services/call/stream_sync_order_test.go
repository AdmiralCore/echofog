package call

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/internal/testutil"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The order of a room_sync and the stream signals (docs/protocol/v2/drafts/stream-sync-order.md).
// The coordinator floods a stream's tree and its close down the voice tree, and sends a room_sync to
// one member directly. A member fed through another one gets the two over different links, which
// keep no order between them.

// relayedViewer is a member the coordinator reaches through another member.
func relayedViewer(t *testing.T, nodes []*testNode) *testNode {
	t.Helper()
	coord := nodes[0]
	coord.cm.mu.RLock()
	defer coord.cm.mu.RUnlock()
	for _, nd := range nodes[1:] {
		if p, ok := coord.cm.activeRoom.VoiceManifest.ParentMap[nd.id]; ok && p.PrimaryParent != coord.id {
			return nd
		}
	}
	t.Fatal("every member hangs under the coordinator: the room has no relayed member")
	return nil
}

// streamAt is what one member holds of a stream: the wish to watch it, the playing and the tree.
func streamAt(nd *testNode, streamID string) (wanted, plays, known bool) {
	nd.cm.mu.RLock()
	defer nd.cm.mu.RUnlock()
	room := nd.cm.activeRoom
	_, known = room.StreamEngine.GetStreamManifest(streamID)
	return room.watching[streamID], room.Dispatcher.IsWatchingStream(streamID), known
}

// keepsPlaying publishes units until the viewer gets one it did not have.
func keepsPlaying(t *testing.T, broadcaster, viewer *testNode, streamID string, next *uint32) bool {
	t.Helper()
	before := viewer.log.count(media.FrameVideo, broadcaster.id, streamID)
	return assert.Eventually(t, func() bool {
		*next++
		_ = broadcaster.cm.PublishVideo(streamID, unit(*next, 900))
		return viewer.log.count(media.FrameVideo, broadcaster.id, streamID) > before
	}, testutil.Slow(5*time.Second), 100*time.Millisecond, "no new unit of %s reaches the viewer", streamID)
}

// startAndWatch starts a stream and has the viewer watch it until a unit plays.
func startAndWatch(t *testing.T, broadcaster, viewer *testNode, streamID string, next *uint32) {
	t.Helper()
	q, err := tree.QualityByID("720p30")
	require.NoError(t, err)
	require.NoError(t, broadcaster.cm.StartStream(streamID, "screen", q))
	require.Eventually(t, func() bool {
		_, _, known := streamAt(viewer, streamID)
		return known
	}, testutil.Slow(5*time.Second), 20*time.Millisecond, "the viewer did not learn of the stream")
	require.NoError(t, viewer.cm.WatchStream(streamID))
	waitInStreamTree(t, viewer, streamID)
	require.True(t, keepsPlaying(t, broadcaster, viewer, streamID, next))
}

// signalIs reports whether a frame of the test mesh is a call signal of this action.
func signalIs(payload []byte, action signaling.SignalAction) bool {
	env, err := signaling.DecodeSignal(payload)
	return err == nil && env.Action == action
}

func streamEnded(t *testing.T, viewer *testNode, streamID string, why string) {
	t.Helper()
	require.Eventually(t, func() bool {
		wanted, plays, known := streamAt(viewer, streamID)
		return !wanted && !plays && !known
	}, testutil.Slow(10*time.Second), 20*time.Millisecond, why)
}

// A room_sync the coordinator built before a stream started, arriving after the stream's tree, is
// older than the stream: it says nothing about its end. The viewer keeps watching.
func TestRoom_AStaleRoomSyncKeepsTheWatchedStream(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 4)
	coord, viewer := nodes[0], relayedViewer(t, nodes)

	// hold the next room_sync on the direct link from the coordinator to the viewer, and only it
	held := make(chan []byte, 1)
	m.mu.Lock()
	m.dropTo = func(from, to types.PeerID, _ transport.Kind, payload []byte) bool {
		if from != coord.id || to != viewer.id || !signalIs(payload, signaling.ActionRoomSync) {
			return false
		}
		select {
		case held <- append([]byte(nil), payload...):
			return true
		default:
			return false
		}
	}
	m.mu.Unlock()
	viewer.cm.mu.Lock()
	viewer.cm.sendLocked(viewer.cm.activeRoom, coord.id, signaling.ActionSyncRequest, nil)
	viewer.cm.unlockAndFlush()

	var stale []byte
	select {
	case stale = <-held:
	case <-time.After(testutil.Slow(5 * time.Second)):
		t.Fatal("the coordinator sent no room_sync")
	}

	var seq uint32
	startAndWatch(t, coord, viewer, "screen_1", &seq)

	// it is older than the stream, and nothing but that: the same voice epoch, so it is taken
	env, err := signaling.DecodeSignal(stale)
	require.NoError(t, err)
	var rs signaling.RoomSyncPayload
	require.NoError(t, decodePayload(env.Payload, &rs))
	require.Empty(t, rs.Streams, "the held room_sync already names the stream")
	_, epoch := roomEpoch(viewer)
	require.Equal(t, epoch, rs.Voice.Epoch, "the voice tree moved: the room_sync would be refused as stale")

	require.NoError(t, viewer.cm.handleIncomingSignaling(stale, coord.id))

	wanted, plays, known := streamAt(viewer, "screen_1")
	assert.True(t, wanted, "an older room_sync took the watch away")
	assert.True(t, plays, "an older room_sync stopped the playing")
	assert.True(t, known, "an older room_sync closed a live stream")
	if plays {
		keepsPlaying(t, coord, viewer, "screen_1", &seq)
	}
}

// The end of a stream still ends the watch.
func TestRoom_AStreamCloseEndsTheWatch(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 4)
	coord, viewer := nodes[0], relayedViewer(t, nodes)
	var seq uint32
	startAndWatch(t, coord, viewer, "screen_1", &seq)

	require.NoError(t, coord.cm.StopScreenShare("screen_1"))
	streamEnded(t, viewer, "screen_1", "the closed stream is still at the viewer")
}

// A close that never reaches a member is still noticed: whatever replaces "missing from a room_sync
// means closed" must keep this.
func TestRoom_ALostStreamCloseIsStillNoticed(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 4)
	coord, viewer := nodes[0], relayedViewer(t, nodes)
	var seq uint32
	startAndWatch(t, coord, viewer, "screen_1", &seq)

	lost := make(chan struct{}, 1)
	m.mu.Lock()
	m.dropTo = func(_, to types.PeerID, _ transport.Kind, payload []byte) bool {
		if to != viewer.id || !signalIs(payload, signaling.ActionStreamClose) {
			return false
		}
		select {
		case lost <- struct{}{}:
		default:
		}
		return true
	}
	m.mu.Unlock()

	require.NoError(t, coord.cm.StopScreenShare("screen_1"))
	select {
	case <-lost:
	case <-time.After(testutil.Slow(5 * time.Second)):
		t.Fatal("no stream close was on its way to the viewer: the test proves nothing")
	}
	streamEnded(t, viewer, "screen_1", "a stream whose close was lost stays at the viewer")
}

// Nobody outside the call closes a stream with a forged room_sync or heartbeat, whatever epoch it
// claims, under its own name or under the coordinator's.
func TestRoom_AStrangersSyncAndHeartbeatCloseNoStream(t *testing.T) {
	nodes, _, _ := signedRoom(t, 3)
	coord, viewer := nodes[0], nodes[1]
	viewer.cm.OnMedia = viewer.log.tap // signedRoom does not record what a member plays
	var seq uint32
	startAndWatch(t, coord, viewer, "screen_1", &seq)
	_, epoch := roomEpoch(viewer)

	strangerSigner := newTestSigner()
	stranger := strangerSigner.id()
	sendSigned(t, viewer.cm, strangerSigner, stranger, signaling.ActionRoomSync, epoch+1, forgedRoomSync(stranger, epoch+1, viewer.id))
	sendSigned(t, viewer.cm, strangerSigner, stranger, signaling.ActionCoordinatorHeartbeat, epoch+1,
		signaling.CoordinatorHeartbeatPayload{Coordinator: stranger, Epoch: epoch + 1, Members: maxCallMembers})

	// under the coordinator's name, signed by the stranger
	for action, payload := range map[signaling.SignalAction]any{
		signaling.ActionRoomSync:             forgedRoomSync(coord.id, epoch, viewer.id),
		signaling.ActionCoordinatorHeartbeat: signaling.CoordinatorHeartbeatPayload{Coordinator: coord.id, Epoch: epoch, Members: 3},
	} {
		env, err := signaling.EncodeSignedSignal(strangerSigner, action, "room-1", coord.id, epoch, payload)
		require.NoError(t, err)
		assert.Error(t, viewer.cm.handleIncomingSignaling(env, coord.id), "%s signed by a stranger was taken", action)
	}

	lead, now := roomEpoch(viewer)
	assert.Equal(t, coord.id, lead)
	assert.Equal(t, epoch, now)
	wanted, plays, known := streamAt(viewer, "screen_1")
	assert.True(t, wanted && plays && known, "a forged signal touched the stream: wanted %v, plays %v, known %v", wanted, plays, known)
}
