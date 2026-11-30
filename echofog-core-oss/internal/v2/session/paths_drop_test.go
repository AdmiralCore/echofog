package session_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/session"
)

type dropClock struct{ now time.Time }

func (c *dropClock) Now() time.Time                                { return c.now }
func (c *dropClock) AfterFunc(time.Duration, func()) carrier.Timer { return nil }

// After the drop of a node the user named, the first three pauses are short (2, 4, 8 s); a pair
// that still fails then gets the ordinary H15 backoff (120 s, doubling). A success starts over.
func TestPenalizeAfterDropIsBriefThenOrdinary(t *testing.T) {
	clk := &dropClock{now: time.Unix(1_800_000_000, 0)}
	p := session.NewPathPolicy(session.PathPolicyConfig{Clock: clk})
	pair := session.Pair{Host: "192.0.2.1"}

	step := func(want time.Duration) {
		t.Helper()
		until := p.PenalizeAfterDrop(pair)
		if got := until.Sub(clk.now); got != want {
			t.Fatalf("pause %v, want %v", got, want)
		}
		if got, in := p.Backoff(pair); !in || !got.Equal(until) {
			t.Fatalf("backoff %v %v, want %v", got, in, until)
		}
		clk.now = until
	}
	for _, want := range []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 120 * time.Second, 240 * time.Second} {
		step(want)
	}
	p.Succeeded(pair)
	step(2 * time.Second)
}

// A brief pause never shortens a longer window that is already open.
func TestPenalizeAfterDropKeepsALongerWindow(t *testing.T) {
	clk := &dropClock{now: time.Unix(1_800_000_000, 0)}
	p := session.NewPathPolicy(session.PathPolicyConfig{Clock: clk})
	pair := session.Pair{Host: "192.0.2.2"}
	p.Penalize(pair)
	if until := p.PenalizeAfterDrop(pair); until.Sub(clk.now) != 120*time.Second {
		t.Fatalf("the open window became %v", until.Sub(clk.now))
	}
}
