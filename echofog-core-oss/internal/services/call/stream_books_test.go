package call

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// booksFor reports whether the dispatcher still keeps per-stream state of a stream: its counters
// and its sequence numbers. Aggregate counters are not asked about here.
func booksFor(nd *testNode, streamID string) bool {
	nd.cm.mu.RLock()
	room := nd.cm.activeRoom
	nd.cm.mu.RUnlock()
	if room == nil || room.Dispatcher == nil {
		return false
	}
	_, ok := room.Dispatcher.StreamStats()[streamID]
	return ok
}

// waitInStreamTree waits until the viewer is attached to the stream's tree: units published
// before that reach nobody.
func waitInStreamTree(t *testing.T, viewer *testNode, streamID string) {
	t.Helper()
	require.Eventually(t, func() bool {
		sm, ok := viewer.cm.StreamTree(streamID)
		if !ok {
			return false
		}
		_, attached := sm.ParentMap[viewer.id]
		return attached
	}, testutil.Slow(5*time.Second), 20*time.Millisecond, "the viewer is not in the tree of %s", streamID)
}

// A broadcast that ends leaves no per-stream books on either side. A desktop starts a new stream
// for every share (screen_<timestamp>), so books kept after the stream is over grow for the whole
// call: a long call with many shares would hold every stream it ever carried (CALLS-DESKTOP-1
// step 1, part 3: memory does not grow with the time a call runs).
func TestRoom_AStoppedStreamLeavesNoBooks(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	broadcaster, viewer := nodes[0], nodes[1]

	q, err := tree.QualityByID("1080p60")
	require.NoError(t, err)
	require.NoError(t, broadcaster.cm.StartStream("screen_1", "screen", q))
	require.NoError(t, viewer.cm.WatchStream("screen_1"))
	waitInStreamTree(t, viewer, "screen_1")
	for i := 0; i < 20; i++ {
		require.NoError(t, broadcaster.cm.PublishVideo("screen_1", unit(uint32(i), 900)))
	}
	require.Eventually(t, func() bool {
		return viewer.log.count(media.FrameVideo, broadcaster.id, "screen_1") > 0
	}, testutil.Slow(5*time.Second), 20*time.Millisecond, "the viewer got no unit of the stream")
	require.True(t, booksFor(broadcaster, "screen_1"), "the broadcaster keeps books of the stream it broadcasts")
	require.True(t, booksFor(viewer, "screen_1"), "the viewer keeps books of the stream it watches")

	require.NoError(t, broadcaster.cm.StopScreenShare("screen_1"))
	require.Eventually(t, func() bool {
		return !booksFor(broadcaster, "screen_1") && !booksFor(viewer, "screen_1")
	}, testutil.Slow(10*time.Second), 20*time.Millisecond,
		"books of a stopped stream stay: broadcaster %v, viewer %v",
		booksFor(broadcaster, "screen_1"), booksFor(viewer, "screen_1"))
}

// Many shares in one call do not accumulate: after every start and stop the books are those of
// the streams still going on, so a long call does not remember every stream it ever carried.
func TestRoom_ManySharesInOneCallKeepNoHistory(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	broadcaster, viewer := nodes[0], nodes[1]
	q, err := tree.QualityByID("720p30")
	require.NoError(t, err)

	for i := 0; i < 12; i++ {
		id := "screen_" + string(rune('a'+i))
		require.NoError(t, broadcaster.cm.StartStream(id, "screen", q))
		require.NoError(t, viewer.cm.WatchStream(id))
		waitInStreamTree(t, viewer, id)
		require.NoError(t, broadcaster.cm.PublishVideo(id, unit(uint32(i), 700)))
		require.Eventually(t, func() bool {
			return viewer.log.count(media.FrameVideo, broadcaster.id, id) > 0
		}, testutil.Slow(5*time.Second), 20*time.Millisecond, "the viewer got no unit of %s", id)
		require.NoError(t, broadcaster.cm.StopScreenShare(id))
		require.Eventually(t, func() bool {
			return !booksFor(broadcaster, id) && !booksFor(viewer, id)
		}, testutil.Slow(10*time.Second), 20*time.Millisecond, "books of %s stay after it stopped", id)
	}
}

// A stream stopped and started again under the same ID (the core does that itself after a member
// timed out or a room sync missed the stream) is live again: the broadcaster keeps its books, and
// a member that only learns of the new registration, without watching, takes it as live too.
func TestRoom_AStreamStartedAgainUnderItsIDIsLive(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	broadcaster, viewer := nodes[0], nodes[1]
	q, err := tree.QualityByID("720p30")
	require.NoError(t, err)

	require.NoError(t, broadcaster.cm.StartStream("screen_1", "screen", q))
	require.NoError(t, viewer.cm.WatchStream("screen_1"))
	waitInStreamTree(t, viewer, "screen_1")
	require.NoError(t, broadcaster.cm.PublishVideo("screen_1", unit(1, 700)))
	require.NoError(t, broadcaster.cm.StopScreenShare("screen_1"))
	require.Eventually(t, func() bool {
		_, still := viewer.cm.StreamTree("screen_1")
		return !still && !booksFor(broadcaster, "screen_1") && !booksFor(viewer, "screen_1")
	}, testutil.Slow(10*time.Second), 20*time.Millisecond, "the stopped stream did not end")

	require.NoError(t, broadcaster.cm.StartStream("screen_1", "screen", q))
	require.NoError(t, broadcaster.cm.PublishVideo("screen_1", unit(2, 700)))
	assert.True(t, booksFor(broadcaster, "screen_1"), "the broadcaster keeps no book of the stream started again")

	require.Eventually(t, func() bool {
		_, known := viewer.cm.StreamTree("screen_1")
		return known
	}, testutil.Slow(5*time.Second), 20*time.Millisecond, "the viewer did not learn of the new registration")
	viewer.cm.mu.RLock()
	dispatcher := viewer.cm.activeRoom.Dispatcher
	viewer.cm.mu.RUnlock()
	assert.True(t, dispatcher.WantKeyframe("screen_1"), "the member takes the stream started again as dead")
}
