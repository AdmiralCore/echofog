package media

import "testing"

// A loss the NACKs and the parity repair, with no queue building, is the path's random loss.
func TestCongestionOf_RandomLossWithoutQueueIsToleratedUpTo4PercentOfAFewHundredUnits(t *testing.T) {
	cases := []struct {
		loss float64
		q    int
		want Congestion
	}{
		{0.019, 0, PathClean},
		{0.03, 0, PathClean},
		{0.039, 10, PathClean},
		{0.04, 0, PathHold},
		{0.079, 0, PathHold},
		{0.081, 0, PathMild},
		{0.099, 0, PathMild},
		{0.10, 0, PathHeavy},
		{0.03, 40, PathHold}, // a queue of 40 ms holds the climb whatever the loss
	}
	for _, c := range cases {
		if got := CongestionOf(c.loss, c.loss, 100, true, c.q, c.q); got != c.want {
			t.Errorf("loss %.3f queue %d ms: grade %d, want %d", c.loss, c.q, got, c.want)
		}
	}
}

// The same loss means more the more units it was measured over: a window of a hundred units (a
// 600 kbit/s stream) swings by a couple of percent on a path that loses 2 %, a window of thousands
// (a 25 Mbit/s one) does not. STREAM-FIX-7c: eight viewers of a 2K144 stream lost 5 to 9 % without
// a queue, the fixed bands (hold up to 8 %) left the rate at 25-38 Mbit/s and the resends went up
// fivefold.
func TestCongestionOf_TheBandsNarrowWithTheUnitsMeasured(t *testing.T) {
	cases := []struct {
		loss, units float64
		want        Congestion
	}{
		{0.06, 100, PathHold},  // 600 kbit/s: 6 % is noise
		{0.06, 1600, PathMild}, // 12 Mbit/s: 6 % is not
		{0.06, 3000, PathMild}, // 25 Mbit/s
		{0.02, 100, PathClean}, // the lab's loss2 at the floor
		{0.02, 800, PathClean}, // ... and at the preset: it climbs
		{0.03, 100, PathClean},
		{0.03, 3000, PathHold}, // thousands of units: 3 % is real, the rate stays
		{0.03, 800, PathClean}, // 12 Mbit/s: not yet
		{0.035, 3000, PathHold},
		{0.045, 3000, PathHold},
		{0.12, 100, PathHeavy},
		{0.052, 30, PathHold}, // the fewest units: the mild band stops at 9 %, short of heavy
		{0.095, 30, PathMild},
	}
	for _, c := range cases {
		if got := CongestionOf(c.loss, c.loss, c.units, true, 0, 0); got != c.want {
			t.Errorf("loss %.3f of %.0f units: grade %d, want %d", c.loss, c.units, got, c.want)
		}
	}
}
