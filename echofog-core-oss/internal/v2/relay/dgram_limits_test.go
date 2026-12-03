package relay

import (
	"errors"
	"testing"
)

func dialDG(w *world, a, b *side) (*DatagramCircuit, error) {
	return DialDatagram(w.ctx, a.open, a.hub, func(typ uint64, p []byte) error { return a.toR.SendDatagram(typ, p) }, w.rNode, b.node, ConnectOptions{})
}

func refusedUnavailable(err error) bool {
	var re *RefusedError
	return errors.As(err, &re) && re.Reason == ReasonUnavailable
}

// Datagram circuits are counted apart from stream circuits: a pair with its two stream circuits (one
// renewing beside the old one) can still have its datagram circuits, and a third of either is refused.
func TestDatagramCircuitsAreCountedApartFromStreamCircuits(t *testing.T) {
	w := newWorld(t, ServerConfig{})
	a, b := w.join(newTNode(t), "10.0.0.1", true), w.join(newTNode(t), "10.0.0.2", true)
	for i := 0; i < 2; i++ {
		if _, err := a.dial(b); err != nil {
			t.Fatalf("stream circuit %d: %v", i+1, err)
		}
		<-b.in
	}
	if _, err := a.dial(b); !refusedUnavailable(err) {
		t.Fatalf("a third stream circuit of the pair: %v, want a refusal", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := dialDG(w, a, b); err != nil {
			t.Fatalf("datagram circuit %d beside two stream circuits: %v", i+1, err)
		}
		<-b.in
	}
	if _, err := dialDG(w, a, b); !refusedUnavailable(err) {
		t.Fatalf("a third datagram circuit of the pair: %v, want a refusal", err)
	}
}

// The slots a datagram circuit took are given back when it ends.
func TestDatagramCircuitSlotsAreGivenBack(t *testing.T) {
	w := newWorld(t, ServerConfig{Limits: Limits{PerPairDgram: 1}})
	a, b := w.join(newTNode(t), "10.0.0.1", true), w.join(newTNode(t), "10.0.0.2", true)
	d, err := dialDG(w, a, b)
	if err != nil {
		t.Fatal(err)
	}
	<-b.in
	if _, err := dialDG(w, a, b); !refusedUnavailable(err) {
		t.Fatalf("a second datagram circuit with a limit of one: %v", err)
	}
	d.Close()
	waitFor(t, func() bool {
		d2, err := dialDG(w, a, b)
		if err != nil {
			return false
		}
		<-b.in
		_ = d2
		return true
	})
}

// A datagram circuit rides beside every relayed session's stream circuit, so the limits of the relay that count
// circuits (per session, per source IP, in total) count the two kinds apart: a node that is reached through one
// relay by many (a space's link posted for ten newcomers, each with a stream and a datagram circuit to the owner)
// must not lose the stream circuits of its peers to the datagram circuits beside them.
func TestDatagramCircuitsDoNotTakeTheStreamCircuitsPlacesInTheCountedLimits(t *testing.T) {
	cases := []struct {
		name   string
		limits Limits
		// many requesters on distinct IPs to one target (the target's session fills), or one requester to many targets
		oneTarget bool
	}{
		{"per target session", Limits{PerSession: 4}, true},
		{"per source IP", Limits{PerIP: 4}, false},
		{"in total", Limits{Total: 4}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, ServerConfig{Limits: c.limits})
			const n = 4
			peers := make([]*side, n)
			for i := range peers {
				peers[i] = w.join(newTNode(t), "10.0.1."+string(rune('1'+i)), true)
			}
			one := w.join(newTNode(t), "10.0.9.9", true)
			for i := 0; i < n; i++ {
				from, to := one, peers[i]
				if c.oneTarget {
					from, to = peers[i], one
				}
				if _, err := from.dial(to); err != nil {
					t.Fatalf("stream circuit %d: %v", i+1, err)
				}
				<-to.in
			}
			for i := 0; i < n; i++ {
				from, to := one, peers[i]
				if c.oneTarget {
					from, to = peers[i], one
				}
				if _, err := dialDG(w, from, to); err != nil {
					t.Fatalf("datagram circuit %d beside %d full stream circuits: %v", i+1, n, err)
				}
				<-to.in
			}
		})
	}
}

// Counted apart, the datagram circuits are still bounded by the same limits, and give the places back when they end.
func TestDatagramCircuitsAreBoundedByTheCountedLimitsAndGiveThemBack(t *testing.T) {
	cases := []struct {
		name      string
		limits    Limits
		oneTarget bool
	}{
		{"per target session", Limits{PerSession: 2}, true},
		{"per source IP", Limits{PerIP: 2}, false},
		{"in total", Limits{Total: 2}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, ServerConfig{Limits: c.limits})
			peers := make([]*side, 3)
			for i := range peers {
				peers[i] = w.join(newTNode(t), "10.0.1."+string(rune('1'+i)), true)
			}
			one := w.join(newTNode(t), "10.0.9.9", true)
			pair := func(i int) (*side, *side) {
				if c.oneTarget {
					return peers[i], one
				}
				return one, peers[i]
			}
			var held []*DatagramCircuit
			for i := 0; i < 2; i++ {
				from, to := pair(i)
				d, err := dialDG(w, from, to)
				if err != nil {
					t.Fatalf("datagram circuit %d: %v", i+1, err)
				}
				<-to.in
				held = append(held, d)
			}
			from, to := pair(2)
			if _, err := dialDG(w, from, to); err == nil {
				t.Fatal("a third datagram circuit went past a limit of two")
			}
			held[0].Close()
			waitFor(t, func() bool {
				d, err := dialDG(w, from, to)
				if err != nil {
					return false
				}
				<-to.in
				_ = d
				return true
			})
		})
	}
}
