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
func TestPauseAfterADropIsBriefThenOrdinary(t *testing.T) {
	clk := &dropClock{now: time.Unix(1_800_000_000, 0)}
	p := session.NewPathPolicy(session.PathPolicyConfig{Clock: clk})
	pair := session.Pair{Host: "192.0.2.1"}

	step := func(want time.Duration) {
		t.Helper()
		until := p.PenalizeReleased(pair, true)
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
func TestPauseAfterADropKeepsALongerWindow(t *testing.T) {
	clk := &dropClock{now: time.Unix(1_800_000_000, 0)}
	p := session.NewPathPolicy(session.PathPolicyConfig{Clock: clk})
	pair := session.Pair{Host: "192.0.2.2"}
	p.Penalize(pair)
	if until := p.PenalizeReleased(pair, true); until.Sub(clk.now) != 120*time.Second {
		t.Fatalf("the open window became %v", until.Sub(clk.now))
	}
}

// A penalty that waited for the end of a dial run: the slot was already returned, so a carrier of
// the pair that is still open keeps its own.
func TestPenalizeReleasedKeepsTheOpenSlots(t *testing.T) {
	clk := &dropClock{now: time.Unix(1_800_000_000, 0)}
	p := session.NewPathPolicy(session.PathPolicyConfig{Clock: clk})
	for _, c := range []struct {
		host      string
		afterDrop bool
		want      time.Duration
	}{{"192.0.2.3", false, 120 * time.Second}, {"192.0.2.4", true, 2 * time.Second}} {
		pair := session.Pair{Host: c.host}
		if err := p.Acquire(pair); err != nil {
			t.Fatal(err)
		}
		if until := p.PenalizeReleased(pair, c.afterDrop); until.Sub(clk.now) != c.want {
			t.Fatalf("pause %v, want %v", until.Sub(clk.now), c.want)
		}
		if n := p.Open(pair); n != 1 {
			t.Fatalf("%d carriers counted, want the open one kept", n)
		}
	}
}
