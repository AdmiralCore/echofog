package call

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/stretchr/testify/assert"
)

// SEC-KF-1: a keyframe request is a member's signal. A peer with a session and the call ID but no place in the call
// (a former member, an invite holder) must neither make the broadcaster cut a keyframe nor use up the interval a
// member's request needs.
func TestNonMemberCannotRequestAKeyframe(t *testing.T) {
	nodes, signers, _ := signedRoom(t, 3)
	b := nodes[0].cm                       // the broadcaster
	kfStream(t, nodes, nodes[1], nodes[2]) // both members watch it: since SEC-KF-2 only a child may ask

	strangerSigner := newTestSigner()
	stranger := strangerSigner.id()
	before := b.KeyframesServed()
	sendSigned(t, b, strangerSigner, stranger, signaling.ActionKeyframeRequest, 1, "s1")
	serveGathered(b)
	assert.Equal(t, before, b.KeyframesServed(), "a non-member made the broadcaster serve a keyframe")

	// the stranger did not use up the serve interval: a member's request right after it is served
	sendSigned(t, b, signers[1], nodes[1].id, signaling.ActionKeyframeRequest, 2, "s1")
	serveGathered(b)
	assert.Equal(t, before+1, b.KeyframesServed(), "a member's request was not served")

	// the rate limit of members still holds: a second request within the interval is merged
	sendSigned(t, b, signers[2], nodes[2].id, signaling.ActionKeyframeRequest, 3, "s1")
	serveGathered(b)
	assert.Equal(t, before+1, b.KeyframesServed(), "two member requests within the interval served two keyframes")

	// and after the interval it is served again
	b.mu.Lock()
	b.activeRoom.keyframeServed["s1"] = time.Now().Add(-2 * keyframeServeInterval)
	b.mu.Unlock()
	sendSigned(t, b, signers[2], nodes[2].id, signaling.ActionKeyframeRequest, 4, "s1")
	serveGathered(b)
	assert.Equal(t, before+2, b.KeyframesServed(), "a member's request after the interval was not served")
}
