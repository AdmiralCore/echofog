//go:build !android && !ios

package call

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// PIC-KF-0: the key pictures the node asks of its own encoder are counted by reason: a viewer's
// request, the periodic one for the rewind buffer, the window's own (stuck decoder).
func TestKeyframeAsks_AreCountedByReason(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	b, w := nodes[1], nodes[0]
	clk := &rwClock{t: time.Now()}
	b.cm.now = clk.now
	w.cm.now = clk.now
	enc := rwEncoder{clk: clk.now}
	b.cm.SetLocalEncoder("screen", &enc)
	q, _ := tree.QualityByID("1080p60")
	require.NoError(t, b.cm.StartStream("s", "screen", q))
	require.NoError(t, w.cm.WatchStream("s"))
	require.Eventually(t, func() bool {
		sm, ok := b.cm.StreamTree("s")
		return ok && len(sm.DistributionTree[b.id]) > 0
	}, 5*time.Second, 20*time.Millisecond)
	time.Sleep(300 * time.Millisecond)
	base := b.cm.KeyframeAsks()

	// rewind: the periodic request of the source
	clk.advance(11 * time.Second)
	b.cm.mu.Lock()
	b.cm.clipKeyframesLocked(b.cm.activeRoom, clk.now())
	b.cm.unlockAndFlush()
	got := b.cm.KeyframeAsks()
	assert.Equal(t, base.Rewind+1, got.Rewind, "the periodic request counts as rewind")
	assert.Equal(t, base.Viewer, got.Viewer)

	// viewer: a child's request, served by the broadcaster
	clk.advance(11 * time.Second)
	require.True(t, w.cm.RequestKeyframe("s"))
	require.Eventually(t, func() bool {
		clk.advance(20 * time.Millisecond) // the window the request is gathered in passes
		return b.cm.KeyframeAsks().Viewer == base.Viewer+1
	}, 5*time.Second, 20*time.Millisecond,
		"a request that came from a viewer counts as viewer")
	assert.Equal(t, base.Rewind+1, b.cm.KeyframeAsks().Rewind, "and not as rewind")

	// user: the window's own request counts on the node it was made on
	assert.Equal(t, base.User+1, w.cm.KeyframeAsks().User, "the window's request counts as user")
	assert.Equal(t, base.User, b.cm.KeyframeAsks().User)
}
