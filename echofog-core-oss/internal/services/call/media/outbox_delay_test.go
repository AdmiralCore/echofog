package media

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// One slow viewer does not make the rate control see a delayed uplink: the delay common to the children is the
// least of theirs. Both backed up, it is the lesser age.
func TestVideoQueueDelayForIsTheDelayAllPeersShare(t *testing.T) {
	snd := &blockedSender{release: make(chan struct{})}
	o := NewOutbox(snd)
	t.Cleanup(func() { close(snd.release); o.Close() })
	slow, other := types.PeerID{1}, types.PeerID{2}
	for _, p := range []types.PeerID{slow, other} {
		require.True(t, o.SendVideo(p, VideoT0, 1, transport.MediaVideo, stamped(0)))
		require.Eventually(t, func() bool { return o.queue(p).video.len() == 0 }, 2*time.Second, time.Millisecond)
	}
	putAged(o.queue(slow), VideoT0, 2, 300*time.Millisecond)
	require.GreaterOrEqual(t, o.VideoQueueDelay(), 300*time.Millisecond, "across peers it is the oldest")
	require.Zero(t, o.VideoQueueDelayFor([]types.PeerID{slow, other}), "one slow viewer holds nobody else")
	require.GreaterOrEqual(t, o.VideoQueueDelayFor([]types.PeerID{slow}), 300*time.Millisecond, "the only viewer's queue is the path")
	require.Zero(t, o.VideoQueueDelayFor(nil))
	putAged(o.queue(other), VideoT0, 3, 120*time.Millisecond)
	d := o.VideoQueueDelayFor([]types.PeerID{slow, other})
	require.GreaterOrEqual(t, d, 120*time.Millisecond)
	require.Less(t, d, 300*time.Millisecond, "the lesser of the two")
}
