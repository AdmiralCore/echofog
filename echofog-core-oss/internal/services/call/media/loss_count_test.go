package media

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// STREAM-METRICS-1a: the units a viewer never got after every repair, and the parity a
// broadcaster sends for them.
func TestStreamCountsUnitsLostForGoodAndParitySent(t *testing.T) {
	b, v, bs, _, viewer := fecPair(t)
	for seq := uint16(1); seq <= 20; seq++ {
		require.NoError(t, b.BroadcastLocalVideo("s1", rtpH264(seq, seq%5 == 0, 1, 1800)))
	}
	require.Eventually(t, func() bool { return len(bs.to(viewer)) == 44 }, time.Second, 5*time.Millisecond, "40 fragments and 4 parities")
	assert.Equal(t, uint64(fecLanes), b.StreamStats()["s1"].ParitySent)

	// units 6 and 7 never come, and no parity does: nothing rebuilds them, nobody resends
	n := 0
	for _, f := range bs.to(viewer) {
		p, err := Decode(f.data)
		require.NoError(t, err)
		if p.Kind == FrameVideoFEC {
			continue
		}
		if n++; n >= 11 && n <= 14 {
			continue
		}
		require.NoError(t, v.ProcessIncomingVideo(f.data, pid(1)))
	}
	assert.Eventually(t, func() bool { return v.StreamStats()["s1"].LostUnits == 2 }, maxLossWait+time.Second, 10*time.Millisecond,
		"counted %+v", v.StreamStats()["s1"])
}
