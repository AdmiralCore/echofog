package session_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/session"
)

// ---- several who dial one pair (acceptance of NETWORK-RETURN-1, B1) ------------------------------

// The carrier limit lets two dials go to a pair at once, and two that dial it are enough to take
// both after every lifting. A pair with a failed dial since its last success has one attempt at a
// time after a lifting: a flapping network costs it three handshakes in the first minute (the two
// of the limit, and one thirty seconds later) and then one in thirty seconds.
func TestForgiveSeveralDialersOfOnePairInAFlappingNetwork(t *testing.T) {
	for _, tc := range []struct{ dialers, every, dial int }{
		{2, 1, 3}, {2, 1, 10}, {4, 1, 3}, {4, 1, 10}, {2, 5, 3}, {4, 5, 10},
	} {
		t.Run(fmt.Sprintf("%d dialers, an event every %d s, a dial of %d s", tc.dialers, tc.every, tc.dial), func(t *testing.T) {
			s := newForgiveStand(t)
			type out struct {
				ends  int
				epoch uint64
			}
			dials := make([]*out, tc.dialers)
			var starts []int
			for second := 0; second < 150; second++ {
				if second%tc.every == 0 {
					s.p.Forgive()
				}
				for i, d := range dials {
					if d != nil && d.ends <= second {
						s.p.PenalizeSince(s.pair, d.epoch)
						dials[i] = nil
					}
				}
				for i := range dials {
					if dials[i] != nil {
						continue
					}
					epoch := s.p.Epoch()
					if s.p.Acquire(s.pair) == nil {
						dials[i] = &out{ends: second + tc.dial, epoch: epoch}
						starts = append(starts, second)
					}
				}
				s.clk.advance(time.Second)
			}
			first := 0
			for _, at := range starts {
				if at < 60 {
					first++
				}
			}
			if first > 3 || len(starts) > 7 {
				t.Fatalf("%d handshakes in the first minute (want at most 3), %d in 150 s (want at most 7): at %v",
					first, len(starts), starts)
			}
		})
	}
}

// One attempt at a time lasts until a dial of the pair succeeds; then the carrier limit is back.
func TestForgiveOneAttemptAtATimeUntilADialSucceeds(t *testing.T) {
	s := newForgiveStand(t)
	if !s.dials() {
		t.Fatal("the first dial")
	}
	s.p.Forgive()
	if err := s.p.Acquire(s.pair); err != nil {
		t.Fatalf("no attempt after the lifting: %v", err)
	}
	if s.p.Acquire(s.pair) == nil {
		t.Fatal("a second attempt while the first is out")
	}
	s.p.Succeeded(s.pair)
	if err := s.p.Acquire(s.pair); err != nil {
		t.Fatalf("the second carrier of the limit after a success: %v", err)
	}
}

// A carrier that works to an address does not take the one attempt of another dial to it: two peers
// can be behind one address.
func TestForgiveALiveCarrierDoesNotStarveTheOtherPeerOfThePair(t *testing.T) {
	s := newForgiveStand(t)
	if err := s.p.Acquire(s.pair); err != nil {
		t.Fatal(err)
	}
	s.p.Succeeded(s.pair) // one peer is there and stays
	if !s.dials() {
		t.Fatal("the dial to the other peer")
	}
	s.p.Forgive()
	if err := s.p.Acquire(s.pair); err != nil {
		t.Fatalf("no attempt for the other peer while the carrier of the first one is open: %v", err)
	}
}

// A lifting that waits for the thirty seconds to end is done only while there is a network: it
// spends neither the window nor one of the six on a device that is offline.
func TestForgiveTheWaitingLiftingWaitsForANetwork(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1_800_000_000, 0)}
	online := true
	s := &forgiveStand{t: t, clk: clk, pair: session.Pair{Host: "203.0.113.10"},
		p: session.NewPathPolicy(session.PathPolicyConfig{Clock: clk, Online: func() bool { return online }})}
	s.p.Forgive()
	if !s.dials() {
		t.Fatal("the first dial")
	}
	clk.advance(10 * time.Second)
	s.p.Forgive() // waits for the end of the thirty seconds
	online = false
	clk.advance(25 * time.Second)
	if s.dials() {
		t.Fatal("the pause was lifted while there is no network")
	}
	online = true
	clk.advance(5 * time.Second)
	if !s.dials() {
		t.Fatal("the lifting was not done once the network was there")
	}
}

// An attempt given up without a result, by a cancelled caller or a repair, gives back what the
// lifting gave it.
func TestForgiveAnAbandonedAttemptGivesItsPassBack(t *testing.T) {
	s := newForgiveStand(t)
	s.p.Forgive()
	if !s.dials() {
		t.Fatal("the first dial")
	}
	s.clk.advance(31 * time.Second)
	s.p.Forgive() // one attempt through the pause
	if err := s.p.Acquire(s.pair); err != nil {
		t.Fatalf("no attempt after the lifting: %v", err)
	}
	s.p.Abandon(s.pair)
	if err := s.p.Acquire(s.pair); err != nil {
		t.Fatalf("the abandoned attempt spent the lifting: %v", err)
	}
}
