package call

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/testutil"
)

// In a room of more than eight a closed microphone sends no voice; up to eight it sends as before.
func TestAClosedMicrophoneSendsNoVoiceInABigRoom(t *testing.T) {
	for _, n := range []int{8, 9} {
		m := newMesh()
		nodes, _ := newRoom(t, m, n)
		a, b := nodes[1], nodes[0] // a member, not the coordinator: it counts the room too
		a.cm.SetMicMuted(true)
		require.NoError(t, a.cm.PublishAudio(rtpPacket(300, 0, speech(60))))
		if n == 8 {
			require.Eventually(t, func() bool { return len(rawAudio(b)) == 1 }, testutil.Slow(5*time.Second), 10*time.Millisecond)
			continue
		}
		time.Sleep(300 * time.Millisecond)
		require.Empty(t, rawAudio(b), "room of %d", n)
		a.cm.SetMicMuted(false)
		require.NoError(t, a.cm.PublishAudio(rtpPacket(301, 960, speech(60))))
		require.Eventually(t, func() bool { return len(rawAudio(b)) == 1 }, testutil.Slow(5*time.Second), 10*time.Millisecond)
		a.cm.SetMicMuted(true)
		require.NoError(t, a.cm.LeaveRoom())
		require.False(t, a.cm.micMuted.Load(), "the next call says it anew")
	}
}
