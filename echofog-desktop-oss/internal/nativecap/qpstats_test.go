package nativecap

import (
	"testing"
	"time"
)

func TestQPTimingRollsASecond(t *testing.T) {
	var q qpTiming
	t0 := time.Unix(1000, 0)
	for i, qp := range []int{30, 40, 50} {
		if _, _, rolled := q.add(t0.Add(time.Duration(i)*400*time.Millisecond), qp); rolled {
			t.Fatalf("frame %d rolled inside the first second", i)
		}
	}
	avg, max, rolled := q.add(t0.Add(1200*time.Millisecond), 20)
	if !rolled || avg != 40 || max != 50 {
		t.Fatalf("first window = %v %v %v, want 40 50 true", avg, max, rolled)
	}
	// the frame that closed the window opens the next one
	avg, max, rolled = q.add(t0.Add(2300*time.Millisecond), 10)
	if !rolled || avg != 20 || max != 20 {
		t.Fatalf("second window = %v %v %v, want 20 20 true", avg, max, rolled)
	}
}

func TestQPTimingIgnoresUnknown(t *testing.T) {
	var q qpTiming
	t0 := time.Unix(1000, 0)
	q.add(t0, 0) // not said: opens no window
	q.add(t0.Add(500*time.Millisecond), 36)
	avg, max, rolled := q.add(t0.Add(1600*time.Millisecond), 38)
	if !rolled || avg != 36 || max != 36 {
		t.Fatalf("window = %v %v %v, want 36 36 true", avg, max, rolled)
	}
}
