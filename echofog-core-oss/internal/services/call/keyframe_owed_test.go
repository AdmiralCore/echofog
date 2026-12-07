//go:build !android && !ios

package call

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A viewer's keyframe request that reaches the broadcaster inside keyframeServeInterval of the last
// key picture is not dropped: the picture it would merge into was asked for before the request came,
// maybe before the viewer was on the path at all. The encoder is asked once more when the interval
// is over, once for any number of such requests, and that one counts as served.
func TestKeyframe_ARequestInsideTheServeIntervalIsServedWhenItEnds(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 3)
	b, w1, w2 := nodes[1], nodes[0], nodes[2]
	clk := &rwClock{t: time.Now()}
	b.cm.now = clk.now
	enc := rwEncoder{clk: clk.now}
	b.cm.SetLocalEncoder("screen", &enc)
	q, _ := tree.QualityByID("1080p60")
	require.NoError(t, b.cm.StartStream("s", "screen", q))
	b.cm.SetRewindEnabled("s", false) // no periodic key pictures for a buffer: only requests count here
	require.NoError(t, w1.cm.WatchStream("s"))
	require.NoError(t, w2.cm.WatchStream("s"))
	require.Eventually(t, func() bool {
		sm, ok := b.cm.StreamTree("s")
		return ok && len(sm.ParentMap) == 2
	}, 5*time.Second, 20*time.Millisecond)
	time.Sleep(300 * time.Millisecond) // the requests of the subscribes themselves have come
	clk.advance(10 * time.Second)      // and are long past

	ask := func(from types.PeerID) {
		b.cm.mu.Lock()
		b.cm.handleKeyframeRequestLocked(b.cm.activeRoom, from, "s", clk.now())
		b.cm.unlockAndFlush()
	}
	tick := func() {
		b.cm.mu.Lock()
		b.cm.keyframeTickLocked(b.cm.activeRoom, clk.now())
		b.cm.unlockAndFlush()
	}
	n0, s0 := enc.count(), b.cm.KeyframesServed()

	ask(w1.id)
	clk.advance(keyframeGather)
	tick()
	require.Equal(t, n0+1, enc.count(), "the first request is served when its window is over")
	clk.advance(10 * time.Millisecond)
	ask(w2.id) // a new viewer's request, 10 ms after the last key picture was asked for
	clk.advance(10 * time.Millisecond)
	ask(w1.id)
	assert.Equal(t, n0+1, enc.count(), "no second key picture inside keyframeServeInterval")

	clk.advance(keyframeServeInterval / 2)
	tick()
	assert.Equal(t, n0+1, enc.count(), "still inside the interval")

	clk.advance(keyframeServeInterval / 2)
	tick()
	assert.Equal(t, n0+2, enc.count(), "the request that came inside the interval is served when it ends")
	assert.Equal(t, s0+2, b.cm.KeyframesServed(), "and counts as served")

	clk.advance(3 * keyframeServeInterval)
	tick()
	tick()
	assert.Equal(t, n0+2, enc.count(), "requests merged in one interval are served once")
}

// A request owed when the stream stops is forgotten with it.
func TestKeyframe_AnOwedRequestGoesWithItsStream(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	b, w := nodes[1], nodes[0]
	clk := &rwClock{t: time.Now()}
	b.cm.now = clk.now
	enc := rwEncoder{clk: clk.now}
	b.cm.SetLocalEncoder("screen", &enc)
	q, _ := tree.QualityByID("1080p60")
	require.NoError(t, b.cm.StartStream("s", "screen", q))
	b.cm.SetRewindEnabled("s", false)
	require.NoError(t, w.cm.WatchStream("s"))
	require.Eventually(t, func() bool {
		sm, ok := b.cm.StreamTree("s")
		return ok && len(sm.ParentMap) == 1
	}, 5*time.Second, 20*time.Millisecond)
	time.Sleep(300 * time.Millisecond)
	clk.advance(10 * time.Second)

	b.cm.mu.Lock()
	b.cm.handleKeyframeRequestLocked(b.cm.activeRoom, w.id, "s", clk.now())
	clk.advance(10 * time.Millisecond)
	b.cm.handleKeyframeRequestLocked(b.cm.activeRoom, w.id, "s", clk.now())
	b.cm.unlockAndFlush()
	n := enc.count()
	require.NoError(t, b.cm.StopScreenShare("s"))
	clk.advance(2 * keyframeServeInterval)
	b.cm.mu.Lock()
	b.cm.keyframeTickLocked(b.cm.activeRoom, clk.now())
	_, owed := b.cm.activeRoom.keyframeOwed["s"]
	b.cm.unlockAndFlush()
	assert.Equal(t, n, enc.count(), "no key picture for a stream that has stopped")
	assert.False(t, owed, "the owed request went with the stream")
}
