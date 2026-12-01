package session_test

import (
	"testing"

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
