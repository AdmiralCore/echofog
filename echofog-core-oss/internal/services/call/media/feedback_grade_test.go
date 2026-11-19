package media

import "testing"

// A loss the NACKs and the parity repair, with no queue building, is the path's random loss.
func TestCongestionOf_RandomLossWithoutQueueIsToleratedUpTo4Percent(t *testing.T) {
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
		{0.08, 0, PathMild},
		{0.099, 0, PathMild},
		{0.10, 0, PathHeavy},
		{0.03, 40, PathHold}, // a queue of 40 ms holds the climb whatever the loss
	}
	for _, c := range cases {
		if got := CongestionOf(c.loss, c.loss, true, c.q, c.q); got != c.want {
			t.Errorf("loss %.3f queue %d ms: grade %d, want %d", c.loss, c.q, got, c.want)
		}
	}
}
