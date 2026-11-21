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

// relayChain puts stream s1 of nodes[0] in the relay's (nodes[1]) own tree engine with nodes[2] under the relay:
// the broadcaster has room for one child, so the second subscriber hangs below the first.
func relayChain(t *testing.T, nodes []*testNode) {
	t.Helper()
	relay := nodes[1].cm
	relay.mu.Lock()
	defer relay.mu.Unlock()
	e := relay.activeRoom.StreamEngine
	_, err := e.RegisterStream("s1", nodes[0].id, "screen", 1000, tree.PeerNodeProfile{UploadKbps: 1000})
	require.NoError(t, err)
	_, err = e.Subscribe("s1", nodes[1].id, tree.PeerNodeProfile{UploadKbps: 40000, MaxRelayChildren: 2})
	require.NoError(t, err)
	sm, err := e.Subscribe("s1", nodes[2].id, tree.PeerNodeProfile{UploadKbps: 40000})
	require.NoError(t, err)
	require.Equal(t, nodes[1].id, sm.ParentMap[nodes[2].id], "the viewer is not under the relay")
	require.Equal(t, nodes[0].id, sm.ParentMap[nodes[1].id], "the relay is not under the broadcaster")
}

// A child's keyframe request that reaches a relay inside keyframeMinInterval of the relay's last request up is not
// dropped: the key picture that request brings may have passed the relay before the child was under it. The relay asks
// its parent once more when the interval is over, once for any number of such requests.
func TestKeyframe_ARelayPassesAChildsRequestThatCameInsideTheIntervalWhenItEnds(t *testing.T) {
	nodes, _, _ := signedRoom(t, 3)
	relayChain(t, nodes)
	r := nodes[1].cm
	clk := &rwClock{t: time.Now().Add(10 * time.Second)} // ahead of the real ticker, which then serves nothing
	r.mu.Lock()
	r.now = clk.now
	r.mu.Unlock()
	ask := func(from types.PeerID) {
		r.mu.Lock()
		r.handleKeyframeRequestLocked(r.activeRoom, from, "s1", clk.now())
		r.unlockAndFlush()
	}
	tick := func() {
		r.mu.Lock()
		r.keyframeTickLocked(r.activeRoom, clk.now())
		r.unlockAndFlush()
	}
	sent := func() time.Time {
		r.mu.RLock()
		defer r.mu.RUnlock()
		return r.activeRoom.keyframeSent["s1"]
	}

	t0 := clk.now()
	ask(nodes[2].id)
	require.Equal(t, t0, sent(), "the first request goes up at once")

	clk.advance(20 * time.Millisecond)
	ask(nodes[0].id) // not the relay's child: neither passed on nor owed
	ask(nodes[2].id) // the child's, 20 ms after the relay asked
	clk.advance(10 * time.Millisecond)
	ask(nodes[2].id)
	assert.Equal(t, t0, sent(), "no second request up inside keyframeMinInterval")

	clk.advance(keyframeMinInterval / 2)
	tick()
	assert.Equal(t, t0, sent(), "still inside the interval")

	clk.advance(keyframeMinInterval / 2)
	tick()
	due := clk.now()
	assert.Equal(t, due, sent(), "the child's request that came inside the interval goes up when it ends")

	for i := 0; i < 20; i++ {
		clk.advance(100 * time.Millisecond)
		tick()
	}
	assert.Equal(t, due, sent(), "requests merged in one interval go up once")
}

// Only the relay's child makes it owe a request: a member that is not under it on the stream does not (SEC-KF-2).
func TestKeyframe_ARelayOwesNothingToAStranger(t *testing.T) {
	nodes, _, _ := signedRoom(t, 3)
	relayChain(t, nodes)
	r := nodes[1].cm
	clk := &rwClock{t: time.Now().Add(10 * time.Second)}
	r.mu.Lock()
	r.now = clk.now
	r.handleKeyframeRequestLocked(r.activeRoom, nodes[2].id, "s1", clk.now())
	t0 := r.activeRoom.keyframeSent["s1"]
	clk.advance(20 * time.Millisecond)
	r.handleKeyframeRequestLocked(r.activeRoom, nodes[0].id, "s1", clk.now())
	clk.advance(keyframeMinInterval)
	r.keyframeTickLocked(r.activeRoom, clk.now())
	_, owed := r.activeRoom.keyframeUpOwed["s1"]
	got := r.activeRoom.keyframeSent["s1"]
	r.unlockAndFlush()
	assert.False(t, owed, "a stranger's request left a debt")
	assert.Equal(t, t0, got, "a stranger's request went up after the interval")
}

// A request owed up a stream the relay is no longer on is forgotten.
func TestKeyframe_ARelaysOwedRequestGoesWithTheStream(t *testing.T) {
	nodes, _, _ := signedRoom(t, 3)
	relayChain(t, nodes)
	r := nodes[1].cm
	clk := &rwClock{t: time.Now().Add(10 * time.Second)}
	r.mu.Lock()
	r.now = clk.now
	r.handleKeyframeRequestLocked(r.activeRoom, nodes[2].id, "s1", clk.now())
	t0 := r.activeRoom.keyframeSent["s1"]
	clk.advance(20 * time.Millisecond)
	r.handleKeyframeRequestLocked(r.activeRoom, nodes[2].id, "s1", clk.now())
	r.activeRoom.StreamEngine.UnregisterStream("s1")
	clk.advance(keyframeMinInterval)
	r.keyframeTickLocked(r.activeRoom, clk.now())
	_, owed := r.activeRoom.keyframeUpOwed["s1"]
	got := r.activeRoom.keyframeSent["s1"]
	r.unlockAndFlush()
	assert.Equal(t, t0, got, "a request went up a stream that has ended")
	assert.False(t, owed, "the owed request did not go with the stream")
}

// The place INV-KF-1 found: the broadcaster's periodic key picture for the viewers' buffers is asked for, and a
// viewer's request comes a few ms later. It is not merged into that picture (asked for before the request came) but
// served once keyframeServeInterval is over, and counted.
func TestKeyframe_ARequestRightAfterAPeriodicKeyPictureIsServedWhenTheIntervalEnds(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	b, w := nodes[1], nodes[0]
	clk := &rwClock{t: time.Now()}
	b.cm.now = clk.now
	enc := rwEncoder{clk: clk.now}
	b.cm.SetLocalEncoder("screen", &enc)
	q, _ := tree.QualityByID("1080p60")
	require.NoError(t, b.cm.StartStream("s", "screen", q)) // buffered: periodic key pictures on
	require.NoError(t, w.cm.WatchStream("s"))
	require.Eventually(t, func() bool {
		sm, ok := b.cm.StreamTree("s")
		return ok && len(sm.DistributionTree[b.id]) > 0
	}, 5*time.Second, 20*time.Millisecond)
	time.Sleep(300 * time.Millisecond) // the subscribe's own request has come
	clk.advance(10 * time.Second)      // and is long past, as is any periodic one

	tick := func() {
		b.cm.mu.Lock()
		b.cm.keyframeTickLocked(b.cm.activeRoom, clk.now())
		b.cm.unlockAndFlush()
	}
	n0, s0 := enc.count(), b.cm.KeyframesServed()
	tick()
	require.Equal(t, n0+1, enc.count(), "the periodic key picture for the buffer")
	require.Equal(t, s0, b.cm.KeyframesServed(), "a periodic one is not a served request")

	clk.advance(5 * time.Millisecond)
	b.cm.mu.Lock()
	b.cm.handleKeyframeRequestLocked(b.cm.activeRoom, w.id, "s", clk.now())
	b.cm.unlockAndFlush()
	assert.Equal(t, n0+1, enc.count(), "no second key picture inside keyframeServeInterval")

	for i := 0; i < 9; i++ { // up to 905 ms after the periodic one
		clk.advance(100 * time.Millisecond)
		tick()
	}
	assert.Equal(t, n0+1, enc.count(), "still inside the interval")
	clk.advance(100 * time.Millisecond)
	tick()
	assert.Equal(t, n0+2, enc.count(), "the viewer's request is served when the interval ends, not at the next periodic one")
	assert.Equal(t, s0+1, b.cm.KeyframesServed(), "and counts as served")
}
