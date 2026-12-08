package media

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func qitem(at time.Time, c VideoClass, frame uint64) videoItem {
	return videoItem{at: at, class: c, frame: frame}
}

// Past the age limit the T2 packets go first, whole frames of them; the base layer waits on.
func TestVideoQueueCutsOldT2WholeFramesFirst(t *testing.T) {
	q := newVideoQueue()
	t0 := time.Now()
	q.put(qitem(t0, VideoT0, 1))
	q.put(qitem(t0.Add(10*time.Millisecond), VideoT2, 2))
	q.put(qitem(t0.Add(200*time.Millisecond), VideoT2, 2)) // same frame, young: goes with it
	q.put(qitem(t0.Add(210*time.Millisecond), VideoT2, 3)) // another frame, young: stays
	it, ok, t2, t1, flushed := q.take(t0.Add(300*time.Millisecond), 250*time.Millisecond)
	require.True(t, ok)
	require.False(t, flushed)
	require.Equal(t, VideoT0, it.class, "the base layer is served, not cut")
	require.Equal(t, 2, t2)
	require.Equal(t, 0, t1)
	require.Equal(t, 1, q.len()-0, "the young frame stays")
}

// T1 is cut when T2 was not enough; a base layer older than two limits flushes everything.
func TestVideoQueueCutsT1ThenFlushesOnlyAtTwoLimits(t *testing.T) {
	q := newVideoQueue()
	t0 := time.Now()
	q.put(qitem(t0, VideoT0, 1))
	q.put(qitem(t0, VideoT1, 2))
	q.put(qitem(t0.Add(400*time.Millisecond), VideoT0, 3))
	it, ok, _, t1, flushed := q.take(t0.Add(300*time.Millisecond), 250*time.Millisecond)
	require.True(t, ok)
	require.Equal(t, 1, t1)
	require.False(t, flushed, "a base layer under two limits is kept")
	require.Equal(t, VideoT0, it.class)
	require.Equal(t, uint64(1), it.frame, "the old base layer is served, not cut")

	q2 := newVideoQueue()
	q2.put(qitem(t0, VideoT0, 1))
	q2.put(qitem(t0.Add(100*time.Millisecond), VideoT0, 2))
	_, ok, _, _, flushed = q2.take(t0.Add(600*time.Millisecond), 250*time.Millisecond)
	require.True(t, flushed)
	require.False(t, ok)
	require.Zero(t, q2.len())
}

// A full queue gives way to a more important packet by dropping the oldest of an upper layer.
func TestVideoQueueFullMakesRoomByLayer(t *testing.T) {
	q := newVideoQueue()
	now := time.Now()
	for i := 0; i < videoQueueLen; i++ {
		q.put(qitem(now, VideoT2, 0))
	}
	ok, ev := q.put(qitem(now, VideoT0, 1))
	require.True(t, ok)
	require.True(t, ev)
	ok, _ = q.put(qitem(now, VideoT2, 0))
	require.False(t, ok, "nothing less important than T2 to give way")
}
