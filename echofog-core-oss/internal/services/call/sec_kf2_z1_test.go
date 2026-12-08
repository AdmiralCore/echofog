package call

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// SEC-KF-2 З1 (M19): the membership gate on a keyframe request was shadowed by the "direct child"
// check, so removing ActionKeyframeRequest from memberOnly never failed a test (a stranger is also
// not a child, and the child check refused it first). This covers the case the accept report named:
// a node that is still the broadcaster's child in the stream's ParentMap, but no longer a connected
// member (a stale stream view after a leave or timeout). Its keyframe request must be refused by the
// membership gate, not served through the child check.
func TestDroppedMemberStillInParentMapCannotRequestAKeyframe(t *testing.T) {
	assert.True(t, memberOnly(signaling.ActionKeyframeRequest), "keyframe_request is not member-only")

	nodes, signers, m := signedRoom(t, 2)
	b := nodes[0].cm
	// Stop the node's heartbeats so they cannot re-admit it after we drop it below: the point is a
	// stale view, not a race with its own liveness pulse. It stays a member in ConnectedPeers.
	m.kill(nodes[1].id)
	kfStream(t, nodes, nodes[1])

	// positive control: while the node is a connected member, its keyframe request is served
	before := b.KeyframesServed()
	sendSigned(t, b, signers[1], nodes[1].id, signaling.ActionKeyframeRequest, 1, "s1")
	serveGathered(b)
	assert.Equal(t, before+1, b.KeyframesServed(), "our connected child's keyframe request was not served")

	// The node is no longer a connected member, but it is still our child on the stream: only the
	// membership gate can refuse the request that follows, the child check lets it through.
	b.mu.Lock()
	delete(b.activeRoom.ConnectedPeers, nodes[1].id)
	sm, ok := b.activeRoom.StreamEngine.GetStreamManifest("s1")
	var parent types.PeerID
	stillChild := false
	if ok {
		parent, stillChild = sm.ParentMap[nodes[1].id]
	}
	// the serve interval must not swallow a request that should be refused
	b.activeRoom.keyframeServed["s1"] = time.Now().Add(-2 * keyframeServeInterval)
	b.mu.Unlock()
	require.True(t, ok, "stream s1 not found")
	require.True(t, stillChild && parent == nodes[0].id, "the node is no longer our child on the stream")

	before = b.KeyframesServed()
	sendSigned(t, b, signers[1], nodes[1].id, signaling.ActionKeyframeRequest, 2, "s1")
	serveGathered(b)
	assert.Equal(t, before, b.KeyframesServed(),
		"a node still in the stream's ParentMap but no longer a member made the broadcaster serve a keyframe")
}
