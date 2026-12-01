package app

import (
	"testing"
	"time"
)

// The repeat of a join message is spread by ±20 % (AD13), so that many newcomers do not come at once.
func TestJoinDelayIsSpread(t *testing.T) {
	for _, c := range []struct {
		r    float64
		want time.Duration
	}{{0, 24 * time.Minute}, {0.5, 30 * time.Minute}, {1, 36 * time.Minute}} {
		if got := joinDelay(c.r); got != c.want {
			t.Errorf("joinDelay(%v) = %v, want %v", c.r, got, c.want)
		}
	}
}
