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
