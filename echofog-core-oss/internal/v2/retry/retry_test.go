package retry

import (
	"testing"
	"time"
)

func TestBackoffGrowsToItsCeilingAndIsSpread(t *testing.T) {
	for n, upper := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 10 * time.Second, 10 * time.Second} {
		seen := map[time.Duration]bool{}
		var most time.Duration
		for range 200 {
			d := Backoff(time.Second, 10*time.Second, n)
			if d < 0 || d > upper {
				t.Fatalf("n=%d: %v outside [0, %v]", n, d, upper)
			}
			seen[d], most = true, max(most, d)
		}
		if len(seen) < 100 || most < upper/2 {
			t.Fatalf("n=%d: %d different pauses, the longest %v", n, len(seen), most)
		}
	}
	if d := Backoff(time.Second, time.Minute, 1000); d < 0 || d > time.Minute {
		t.Fatalf("a long run of failures: %v", d)
	}
}

func TestSpreadStaysBelowItsBound(t *testing.T) {
	var most time.Duration
	for range 200 {
		d := Spread(ReturnSpread)
		if d < 0 || d >= ReturnSpread {
			t.Fatal(d)
		}
		most = max(most, d)
	}
	if most < time.Second {
		t.Fatalf("not spread: the longest of 200 is %v", most)
	}
}
