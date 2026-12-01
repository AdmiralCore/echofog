//go:build !android && !ios

package call

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// FREEZE-PLI-1: a watching window whose decoder is stuck asks for a key picture of a stream it watches. The request
// goes up the stream's own tree (the existing keyframe request, not a new frame of the wire) and the publisher serves
// it: stuck -> the request reaches the publisher -> a key picture.
func TestKeyframe_AViewerAsksItsPublisherAndTheKeyPictureComes(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 3)
	b, w1, w2 := nodes[1], nodes[0], nodes[2]
	clk := &rwClock{t: time.Now()}
	b.cm.now = clk.now
	w1.cm.now = clk.now
	enc := rwEncoder{clk: clk.now}
	b.cm.SetLocalEncoder("screen", &enc)
	q, _ := tree.QualityByID("1080p60")
	require.NoError(t, b.cm.StartStream("s", "screen", q))
	b.cm.SetRewindEnabled("s", false)
	require.NoError(t, w1.cm.WatchStream("s"))
	require.NoError(t, w2.cm.WatchStream("s"))
	require.Eventually(t, func() bool {
		sm, ok := b.cm.StreamTree("s")
		return ok && len(sm.ParentMap) == 2
	}, 5*time.Second, 20*time.Millisecond)
	time.Sleep(300 * time.Millisecond)
	clk.advance(10 * time.Second)

	n0, s0 := enc.count(), b.cm.KeyframesServed()
	require.True(t, w1.cm.RequestKeyframe("s"), "the first request is asked")
	require.Eventually(t, func() bool { return enc.count() == n0+1 }, 5*time.Second, 20*time.Millisecond)
	assert.Equal(t, s0+1, b.cm.KeyframesServed(), "the publisher served the key picture")
}

// FREEZE-PLI-1: at most one such request a second per stream; the call reports whether it asked
func TestKeyframe_AViewerAsksAtMostOncePerSecondPerStream(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	w := nodes[0]
	clk := &rwClock{t: time.Now()}
	w.cm.now = clk.now
	w.cm.mu.Lock()
	w.cm.activeRoom = w.cm.activeRoom // the room exists from the join
	w.cm.mu.Unlock()
	assert.True(t, w.cm.RequestKeyframe("s"), "the first asks")
	clk.advance(500 * time.Millisecond)
	assert.False(t, w.cm.RequestKeyframe("s"), "inside the second: not again")
	clk.advance(600 * time.Millisecond)
	assert.True(t, w.cm.RequestKeyframe("s"), "after the second: asks again")
}
