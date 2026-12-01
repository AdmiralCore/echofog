package session_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/session"
)

// A change of the network ends the pauses of the carrier pairs, and a failure of a dial that began
// before it does not start one on the new network. The carriers that are open stay counted.
func TestForgiveEndsThePausesAndOvertakesWhatBeganBefore(t *testing.T) {
	p := session.NewPathPolicy(session.PathPolicyConfig{})
	pair := session.Pair{Host: "203.0.113.10"}
	acquire := func() {
		t.Helper()
		if err := p.Acquire(pair); err != nil {
			t.Fatalf("Acquire: %v", err)
		}
	}

	acquire()
	acquire() // two carriers: one that fails now, one still out
	old := p.Epoch()
	p.PenalizeSince(pair, old)
	if _, paused := p.Backoff(pair); !paused {
		t.Fatal("a failure of the current network starts no pause")
	}

	p.Forgive()
	if _, paused := p.Backoff(pair); paused {
		t.Fatal("the pause outlived the change of the network")
	}
	if n := p.Open(pair); n != 1 {
		t.Fatalf("%d carriers counted after the change, want the 1 still out", n)
	}

	p.PenalizeSince(pair, old) // the dial that was out fails now
	if _, paused := p.Backoff(pair); paused {
		t.Fatal("a dial that began before the change left a pause after it")
	}
	if n := p.Open(pair); n != 0 {
		t.Fatalf("%d carriers counted, want the slot returned", n)
	}

	acquire()
	p.PenalizeSince(pair, p.Epoch())
	if _, paused := p.Backoff(pair); !paused {
		t.Fatal("a failure after the change starts no pause")
	}
}

// ---- the limits of Forgive (decisions.md, H15 with a change of the network) -------------------

// forgiveStand is a policy on a manual clock with one pair.
type forgiveStand struct {
	t    *testing.T
	clk  *fakeClock
	p    *session.PathPolicy
	pair session.Pair
}

func newForgiveStand(t *testing.T) *forgiveStand {
	clk := &fakeClock{t: time.Unix(1_800_000_000, 0)}
	return &forgiveStand{t: t, clk: clk, p: session.NewPathPolicy(session.PathPolicyConfig{Clock: clk}),
		pair: session.Pair{Host: "203.0.113.10", SNI: "example.com"}}
}

// dials makes one dial that fails on the network it began on, and says whether it was allowed.
func (s *forgiveStand) dials() bool {
	epoch := s.p.Epoch()
	if s.p.Acquire(s.pair) != nil {
		return false
	}
	s.p.PenalizeSince(s.pair, epoch)
	return true
}

func (s *forgiveStand) pauseLeft() time.Duration {
	until, paused := s.p.Backoff(s.pair)
	if !paused {
		return 0
	}
	return until.Sub(s.clk.Now())
}

// A network that flaps, twenty events in a minute, costs a pair no more than two handshakes, whether
// a dial fails before the next event or the next event overtakes it.
func TestForgiveTwentyEventsInAMinuteAllowTwoHandshakes(t *testing.T) {
	for _, tc := range []struct {
		name              string
		paused, overtaken bool
	}{
		{"paused before, every dial fails at once", true, false},
		{"paused before, every dial is overtaken", true, true},
		{"never failed, every dial fails at once", false, false},
		{"never failed, every dial is overtaken", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newForgiveStand(t)
			if tc.paused && !s.dials() {
				t.Fatal("the first dial was not allowed")
			}
			handshakes := 0
			out, outEpoch := false, uint64(0) // the dial that is out, when the next event overtakes it
			for second := 0; second < 60; second++ {
				if second%3 == 0 {
					s.p.Forgive()
					if out {
						s.p.PenalizeSince(s.pair, outEpoch)
						out = false
					}
				}
				// whoever wants the peer tries every second
				if !out {
					epoch := s.p.Epoch()
					if s.p.Acquire(s.pair) == nil {
						handshakes++
						if tc.overtaken {
							out, outEpoch = true, epoch
						} else {
							s.p.PenalizeSince(s.pair, epoch)
						}
					}
				}
				s.clk.advance(time.Second)
			}
			if handshakes < 1 || handshakes > 2 {
				t.Fatalf("%d handshakes on the pair in a minute of twenty events, want 1 or 2", handshakes)
			}
		})
	}
}

// Within ten minutes of the last time, an event gives a pair one attempt at once; when it fails the
// ladder goes on from where it was. After ten quiet minutes an event lifts the pause completely.
func TestForgiveKeepsTheLadderUntilTenQuietMinutes(t *testing.T) {
	s := newForgiveStand(t)
	if !s.dials() {
		t.Fatal("the first dial")
	}
	s.p.Forgive() // the first event: nothing before it, all is lifted
	if !s.dials() {
		t.Fatal("no dial after the first event")
	}
	if got := s.pauseLeft(); got != 120*time.Second {
		t.Fatalf("the pause after it %s, want 2m", got)
	}
	s.clk.advance(31 * time.Second)
	s.p.Forgive()
	if !s.dials() {
		t.Fatal("no attempt at once after the event")
	}
	if got := s.pauseLeft(); got != 240*time.Second {
		t.Fatalf("the pause after the failed attempt %s, want 4m: the ladder goes on", got)
	}
	if s.dials() {
		t.Fatal("a second attempt got through the pause")
	}

	s.clk.advance(10 * time.Minute)
	if !s.dials() { // the pause ran out by itself; it fails and climbs on
		t.Fatal("the pause did not run out")
	}
	if got := s.pauseLeft(); got != 480*time.Second {
		t.Fatalf("the third step %s, want 8m", got)
	}
	s.p.Forgive() // more than ten minutes after the last event
	if got := s.pauseLeft(); got != 0 {
		t.Fatalf("%s of the pause left after ten quiet minutes, want none", got)
	}
	if !s.dials() || !(s.pauseLeft() == 120*time.Second) {
		t.Fatalf("the ladder did not start over: %s", s.pauseLeft())
	}
}

// An event soon after another is not lost: what it lifts is lifted when the thirty seconds are over.
func TestForgiveInsideThirtySecondsWaitsForTheirEnd(t *testing.T) {
	s := newForgiveStand(t)
	s.p.Forgive()
	if !s.dials() {
		t.Fatal("the first dial")
	}
	s.clk.advance(10 * time.Second)
	s.p.Forgive()
	if s.dials() {
		t.Fatal("a second lifting within thirty seconds")
	}
	s.clk.advance(19 * time.Second)
	if s.dials() {
		t.Fatal("the pause was lifted before the thirty seconds were over")
	}
	s.clk.advance(time.Second)
	if !s.dials() {
		t.Fatal("the event inside the thirty seconds was lost")
	}
	if s.dials() {
		t.Fatal("more than one attempt for it")
	}
}

// No more than six liftings in ten minutes: beyond them an event leaves the pauses alone.
func TestForgiveAtMostSixTimesInTenMinutes(t *testing.T) {
	s := newForgiveStand(t)
	if !s.dials() {
		t.Fatal("the first dial")
	}
	for i := 1; i <= 8; i++ {
		s.clk.advance(31 * time.Second)
		s.p.Forgive()
		if got, want := s.dials(), i <= 6; got != want {
			t.Fatalf("event %d: an attempt allowed %v, want %v", i, got, want)
		}
	}
	// the first of the six is now more than ten minutes old: one more
	s.clk.advance(10*time.Minute - 7*31*time.Second + time.Second)
	s.p.Forgive()
	if !s.dials() {
		t.Fatal("no lifting once the first of the six is ten minutes old")
	}
}
