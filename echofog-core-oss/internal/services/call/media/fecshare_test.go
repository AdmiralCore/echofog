package media

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// E30-FEC-1c: a stream's parity goes out at the share set for it, none at none.
func TestParityShareOfAStreamIsWhatIsSet(t *testing.T) {
	for share, want := range map[float64]int{0: 0, 0.05: 1, 0.20: 2} {
		b, _, bs, _, viewer := fecPair(t)
		b.SetParityShare("s1", share)
		assert.InDelta(t, share, b.ParityShare("s1"), 1e-9)
		for seq := uint16(1); seq <= 10; seq++ {
			require.NoError(t, b.BroadcastLocalVideo("s1", rtpH264(seq, seq == 10, 1, 600)))
		}
		b.flushParities(time.Now().Add(time.Second))
		require.Eventually(t, func() bool { return len(bs.to(viewer)) >= 10+want }, time.Second, 5*time.Millisecond)
		time.Sleep(30 * time.Millisecond)
		assert.Len(t, bs.to(viewer), 10+want, "share %v", share)
	}
}
