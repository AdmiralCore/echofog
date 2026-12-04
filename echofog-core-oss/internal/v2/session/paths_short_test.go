package session_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/session"
)

const (
	shortLimit = 15 * time.Second
	shortLasts = 2 * time.Minute
)

// A pair held short is paused at most that long after a failure, an open window included; once the
// hold is over the ordinary ladder is back, and other pairs never had it.
func TestAHeldPairIsPausedBriefly(t *testing.T) {
	clk := &dropClock{now: time.Unix(1_800_000_000, 0)}
	p := session.NewPathPolicy(session.PathPolicyConfig{Clock: clk})
	held, other := session.Pair{Host: "192.0.2.1"}, session.Pair{Host: "192.0.2.2"}
	for range 4 {
		p.Penalize(held)
		p.Penalize(other)
	}
	left := func(pair session.Pair) time.Duration {
		until, in := p.Backoff(pair)
		if !in {
			return 0
		}
		return until.Sub(clk.now)
	}
	long := left(other)

	p.HoldShort(held, shortLimit, shortLasts)
	if got := left(held); got > shortLimit {
		t.Fatalf("the open window stays %v", got)
	}
	if got := left(other); got != long {
		t.Fatalf("another pair: %v, was %v", got, long)
	}
	// the window is counted from the failure: holding again and again does not move it
	clk.now = clk.now.Add(10 * time.Second)
	p.HoldShort(held, shortLimit, shortLasts)
	clk.now = clk.now.Add(6 * time.Second)
	if err := p.Acquire(held); err != nil {
		t.Fatal(err)
	}
	p.Penalize(held)
	if got := left(held); got != shortLimit {
		t.Fatalf("a failure while held: %v", got)
	}
	if got := p.PenalizeReleased(held, true).Sub(clk.now); got > shortLimit {
		t.Fatalf("a penalty after a drop while held: %v", got)
	}

	clk.now = clk.now.Add(shortLasts + time.Second)
	p.Penalize(held)
	if got := left(held); got < 120*time.Second {
		t.Fatalf("after the hold: %v, want the ordinary ladder", got)
	}
}
