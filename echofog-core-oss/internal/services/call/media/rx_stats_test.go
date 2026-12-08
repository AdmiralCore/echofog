package media

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// STREAM-METRICS-1a: what a viewer's side of a stream sees on its way in and in its repair.

// wireOf is the video fragments (no parity) a broadcaster sends for units of two fragments each.
func wireOf(t *testing.T, units int) (v *MediaDispatcher, frags [][]byte) {
	b, v, bs, _, viewer := fecPair(t)
	for seq := 1; seq <= units; seq++ {
		require.NoError(t, b.BroadcastLocalVideo("s1", rtpH264(uint16(seq), seq%5 == 0, 1, 1800)))
	}
	require.Eventually(t, func() bool {
		frags = frags[:0]
		for _, f := range bs.to(viewer) {
			p, err := Decode(f.data)
			require.NoError(t, err)
			if p.Kind == FrameVideo {
				frags = append(frags, f.data)
			}
		}
		return len(frags) == 2*units
	}, time.Second, 5*time.Millisecond)
	return v, frags
}

func feedUnits(t *testing.T, v *MediaDispatcher, frags ...[]byte) {
	t.Helper()
	for _, f := range frags {
		_ = v.ProcessIncomingVideo(f, pid(1))
	}
}

func TestStreamRxCountsArrivalsDuplicatesAndReordering(t *testing.T) {
	v, f := wireOf(t, 4)
	feedUnits(t, v, f[0], f[1], f[1])       // the second twice
	feedUnits(t, v, f[4], f[5], f[2], f[3]) // unit 3 before unit 2
	feedUnits(t, v, f[6], f[7])
	s := v.StreamRx("s1")
	size := uint64(0)
	for _, x := range append([][]byte{f[1]}, f...) {
		size += uint64(len(x))
	}
	assert.Equal(t, uint64(9), s.Packets)
	assert.Equal(t, size, s.Bytes)
	assert.Equal(t, uint64(1), s.Duplicates)
	assert.Equal(t, uint64(2), s.Reordered)
	assert.GreaterOrEqual(t, s.JitterMs, 0.0)
	assert.Equal(t, StreamRx{}, v.StreamRx("nobody's"))
}

func TestStreamRxTellsHowLongAUnitTookToCome(t *testing.T) {
	v, f := wireOf(t, 3)
	feedUnits(t, v, f[0], f[1], f[2])
	time.Sleep(60 * time.Millisecond)
	feedUnits(t, v, f[3])
	s := v.StreamRx("s1")
	assert.GreaterOrEqual(t, s.AssembleP95Ms, 50)
	assert.Less(t, s.AssembleP50Ms, 20)
	feedUnits(t, v, f[4], f[5])
	assert.Less(t, v.StreamRx("s1").AssembleP95Ms, 20, "the figures are those since the last read")
}

func TestStreamCountsWhatARequestBroughtAndWhatCameTooLate(t *testing.T) {
	v, f := wireOf(t, 8)
	asked := make(chan struct{}, 16)
	v.OnVideoNack = func(string, []NackEntry) { asked <- struct{}{} }
	feedUnits(t, v, f[0], f[1], f[4], f[5]) // unit 2 is missing
	select {
	case <-asked:
	case <-time.After(time.Second):
		t.Fatal("unit 2 was not asked for")
	}
	feedUnits(t, v, f[2], f[3]) // the resend
	assert.Equal(t, uint64(1), v.StreamStats()["s1"].NackRepaired)

	feedUnits(t, v, f[8], f[9]) // unit 4 is missing, and stays missing until it is given up
	require.Eventually(t, func() bool { return v.StreamStats()["s1"].LostUnits == 1 }, maxLossWait+time.Second, 10*time.Millisecond)
	feedUnits(t, v, f[6], f[7])
	assert.Equal(t, uint64(1), v.StreamStats()["s1"].Late)
}
