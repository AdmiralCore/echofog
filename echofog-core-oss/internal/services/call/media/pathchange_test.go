package media

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// REG-PATH-1. The viewer measures its queue above the lowest delay of the last ten seconds. When
// the media moves to another path that lowest is the old path's: onto a longer path every packet
// reads as queued, and onto a shorter one the packets still on their way along the old path are
// overtaken, asked for again and counted as lost.

// before is a meter that has watched a stream for two seconds on a path of the given delay.
func before(delay int64) (*rxMeter, *uint32, int) {
	r, seq := newRxMeter(), new(uint32)
	for w := range 8 {
		feed(r, seq, 250, int64(w)*250, nil, func(i int) int64 { return delay + int64(i%5) })
		r.window(FeedbackInterval)
	}
	return r, seq, 8
}

// after runs ten seconds on the new path and returns the grade of each window; overtaken units of
// the first window were asked for again.
func after(r *rxMeter, seq *uint32, from int, overtaken float64, delay func(i int) int64) (got []Feedback) {
	for w := from; w < from+40; w++ {
		feed(r, seq, 250, int64(w)*250, nil, delay)
		if w == from {
			r.lost += overtaken
		}
		got = append(got, r.window(FeedbackInterval))
	}
	return got
}

func TestPathChange_OntoAShorterPathCutsNothing(t *testing.T) {
	// round trip 80 ms to 20 ms: one way 40 to 10; at a thousand units a second the 30 ms of the
	// shorter way and a queue of as much on the old one are sixty units overtaken at the switch
	r, seq, w := before(40)
	r.newPath()
	for i, f := range after(r, seq, w, 60, func(i int) int64 { return 10 + int64(i%5) }) {
		assert.Less(t, f.Level, PathMild, "window %d: %+v", i, f)
	}
}

func TestPathChange_OntoALongerPathIsNoCongestion(t *testing.T) {
	// round trip 20 ms to 80 ms on a path that jitters by 25 ms: read against the old path's
	// lowest delay it is some forty milliseconds of queue for ten seconds
	r, seq, w := before(10)
	r.newPath()
	got := after(r, seq, w, 0, func(i int) int64 { return 40 + int64(i%25) })
	for i, f := range got {
		assert.Equal(t, PathClean, f.Level, "window %d: %+v", i, f)
		assert.Less(t, f.DelayMs, 20, "window %d: the new path's own delay is no queue", i)
	}
}

// The reset does not blind the meter: a queue on the new path is told.
func TestPathChange_AQueueOnTheNewPathIsStillSeen(t *testing.T) {
	r, seq, w := before(10)
	r.newPath()
	got := after(r, seq, w, 0, func(i int) int64 { return 40 })
	assert.Equal(t, PathClean, got[len(got)-1].Level)
	for k := range 3 {
		feed(r, seq, 250, int64(w+40+k)*250, nil, func(int) int64 { return 340 })
		got = append(got, r.window(FeedbackInterval))
	}
	assert.GreaterOrEqual(t, got[len(got)-1].Level, PathHeavy)
}
