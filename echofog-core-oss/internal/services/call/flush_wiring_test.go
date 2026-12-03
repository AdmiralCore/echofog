//go:build !android && !ios

package call

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type directSender struct {
	media.FrameSender
	direct map[types.PeerID]bool
}

func (d directSender) DirectLink(p types.PeerID) bool { return d.direct[p] }

// The call hands its send queue the flush handler and the age limit by path (150 ms direct, 250 ms through a relay).
// The sender is never swapped in a running room (the queue's worker reads it): the direct case is a manager of its own.
func TestFlush_TheRoomsOutboxGetsTheAgeLimitAndTheHandler(t *testing.T) {
	nodes, _, _ := signedRoom(t, 2)
	cm := nodes[0].cm
	cm.mu.RLock()
	ob := cm.activeRoom.Dispatcher.Outbox()
	cm.mu.RUnlock()
	require.NotNil(t, ob)
	assert.True(t, ob.HasFlushHandler(), "nobody asks for a keyframe after a flush")
	assert.Equal(t, 250*time.Millisecond, ob.AgeLimitFor(types.PeerID{0xee}), "a peer with no direct link")

	direct := types.PeerID{0xd1}
	m := &CallManager{sender: directSender{direct: map[types.PeerID]bool{direct: true}}}
	assert.Equal(t, 150*time.Millisecond, m.videoAgeLimit(direct), "direct path")
	assert.Equal(t, 250*time.Millisecond, m.videoAgeLimit(types.PeerID{0xee}), "a peer the transport has no direct link to")
}

// A flushed queue of a child makes the relay ask its parent for a key picture of every stream it feeds that child, and
// of no other.
func TestFlush_AFlushedChildGetsAKeyframeRequestedForItsStreams(t *testing.T) {
	nodes, _, _ := signedRoom(t, 3)
	relayChain(t, nodes)
	r := nodes[1].cm
	clk := &rwClock{t: time.Now().Add(10 * time.Second)}
	r.mu.Lock()
	r.now = clk.now
	r.mu.Unlock()
	sent := func() time.Time {
		r.mu.RLock()
		defer r.mu.RUnlock()
		return r.activeRoom.keyframeSent["s1"]
	}

	r.onVideoFlush(nodes[0].id) // the relay's parent is not fed by the relay
	assert.True(t, sent().IsZero(), "a peer that is not our child made us ask")
	r.onVideoFlush(types.PeerID{0xee})
	assert.True(t, sent().IsZero(), "a stranger made us ask")

	r.onVideoFlush(nodes[2].id)
	assert.Equal(t, clk.now(), sent(), "the flushed child's stream got no keyframe request up")
}
