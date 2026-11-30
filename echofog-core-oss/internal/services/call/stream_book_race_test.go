package call

import (
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/internal/testutil"
	"github.com/stretchr/testify/require"
)

// deliveredFor reads the Delivered counter of a stream's book on one node (0 when absent).
func deliveredFor(nd *testNode, streamID string) uint64 {
	nd.cm.mu.RLock()
	room := nd.cm.activeRoom
	nd.cm.mu.RUnlock()
	if room == nil || room.Dispatcher == nil {
		return 0
	}
	return room.Dispatcher.StreamStats()[streamID].Delivered
}

// bookGate installs the dispatcher gate that parks a delivered video unit between the watching
// read and the book write, and returns channels: entered (the unit is parked) and release (let it
// go). Only the named stream is parked. The release is idempotent so a test that fails early does
// not leave the unit's goroutine parked forever.
func bookGate(streamID string) (entered chan struct{}, release func()) {
	entered = make(chan struct{}, 1)
	resume := make(chan struct{})
	var once sync.Once
	media.SetBookWriteGate(func(id string) {
		if id != streamID {
			return
		}
		select {
		case entered <- struct{}{}:
		default:
		}
		<-resume
	})
	return entered, func() { once.Do(func() { close(resume) }) }
}

// watches reports whether the dispatcher of a node plays a stream.
func watches(nd *testNode, streamID string) bool {
	nd.cm.mu.RLock()
	defer nd.cm.mu.RUnlock()
	return nd.cm.activeRoom.Dispatcher.IsWatchingStream(streamID)
}

// publishUntil publishes units of a stream, one at a time, until arrived says one got where the test
// wants it, and watches again if the viewer has lost its watch. It can: a room sync older than the
// stream may arrive after the stream's tree (the test mesh keeps no order), the viewer then closes a
// live stream as "missing from room sync", and the tree brings the stream back without the watch.
// That is how handleRoomSync was before these tests, and under -race it happens about once in some
// hundreds of runs. The helper logs it.
func publishUntil(t *testing.T, broadcaster, viewer *testNode, streamID string, next *uint32, arrived func() bool, what string) {
	t.Helper()
	viewerStats := func() media.DispatcherStats {
		viewer.cm.mu.RLock()
		defer viewer.cm.mu.RUnlock()
		return viewer.cm.activeRoom.Dispatcher.Stats()
	}
	const attempts = 10
	for attempt := 1; attempt <= attempts; attempt++ {
		if !watches(viewer, streamID) {
			t.Logf("%s: the viewer lost its watch, watching again", what)
			require.NoError(t, viewer.cm.WatchStream(streamID))
			waitInStreamTree(t, viewer, streamID)
		}
		*next++
		require.NoError(t, broadcaster.cm.PublishVideo(streamID, unit(*next, 900)))
		for deadline := time.Now().Add(testutil.Slow(500 * time.Millisecond)); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if arrived() {
				if attempt > 1 {
					t.Logf("%s: took %d units; viewer media: %+v", what, attempt, viewerStats())
				}
				return
			}
		}
	}
	t.Fatalf("%s: none of %d units; viewer media: %+v", what, attempts, viewerStats())
}

// gateEntered reports, once, that a unit is parked at the gate.
func gateEntered(entered chan struct{}) func() bool {
	return func() bool {
		select {
		case <-entered:
			return true
		default:
			return false
		}
	}
}

// An in-flight video unit that read watching=true before the stream was forgotten must not
// resurrect the viewer's book when it writes its counters after ForgetStream (TEST-FIX-4). The
// gate pins the unit in that window, so the race is deterministic instead of one-in-hundreds.
func TestRoom_InFlightUnitAfterForgetDoesNotResurrectBook(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	broadcaster, viewer := nodes[0], nodes[1]

	q, err := tree.QualityByID("1080p60")
	require.NoError(t, err)
	require.NoError(t, broadcaster.cm.StartStream("screen_1", "screen", q))
	require.NoError(t, viewer.cm.WatchStream("screen_1"))
	waitInStreamTree(t, viewer, "screen_1")

	// Warm up: a unit delivered, so the viewer keeps a book.
	var seq uint32
	publishUntil(t, broadcaster, viewer, "screen_1", &seq, func() bool {
		return viewer.log.count(media.FrameVideo, broadcaster.id, "screen_1") > 0 && booksFor(viewer, "screen_1")
	}, "the viewer keeps no book before the race")

	entered, release := bookGate("screen_1")
	defer media.SetBookWriteGate(nil)
	defer release()

	publishUntil(t, broadcaster, viewer, "screen_1", &seq, gateEntered(entered), "no in-flight unit reached the book gate")

	// Forget the stream while the unit is parked: its book must go.
	require.NoError(t, broadcaster.cm.StopScreenShare("screen_1"))
	require.Eventually(t, func() bool {
		return !booksFor(viewer, "screen_1")
	}, testutil.Slow(10*time.Second), 20*time.Millisecond, "the viewer's book is still there after ForgetStream")

	// Resume: the parked unit writes its counters now; it must not bring the book back.
	release()
	require.Never(t, func() bool {
		return booksFor(viewer, "screen_1")
	}, testutil.Slow(500*time.Millisecond), 20*time.Millisecond,
		"an in-flight unit resurrected the book of a forgotten stream")
}

// Positive control: the same in-flight unit, when the stream is not forgotten, still updates the
// book. This pins that the gate itself does not break the book write.
func TestRoom_InFlightUnitUpdatesBookWhenNotForgotten(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	broadcaster, viewer := nodes[0], nodes[1]

	q, err := tree.QualityByID("1080p60")
	require.NoError(t, err)
	require.NoError(t, broadcaster.cm.StartStream("screen_1", "screen", q))
	require.NoError(t, viewer.cm.WatchStream("screen_1"))
	waitInStreamTree(t, viewer, "screen_1")

	var seq uint32
	publishUntil(t, broadcaster, viewer, "screen_1", &seq, func() bool {
		return booksFor(viewer, "screen_1")
	}, "the viewer keeps no book of the stream")
	before := deliveredFor(viewer, "screen_1")

	entered, release := bookGate("screen_1")
	defer media.SetBookWriteGate(nil)
	defer release()

	publishUntil(t, broadcaster, viewer, "screen_1", &seq, gateEntered(entered), "no in-flight unit reached the book gate")

	// No ForgetStream: the parked unit still updates the book when it resumes.
	release()
	require.Eventually(t, func() bool {
		return deliveredFor(viewer, "screen_1") > before
	}, testutil.Slow(5*time.Second), 20*time.Millisecond, "the book was not updated by the in-flight unit")
}
