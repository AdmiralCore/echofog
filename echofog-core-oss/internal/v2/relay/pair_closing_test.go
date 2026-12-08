package relay

import "testing"

// A circuit one end has closed no longer holds a place of its pair, so that a node can call again at
// once; of such circuits there are no more than the limit either.
func TestAClosedEndFreesThePlaceOfThePair(t *testing.T) {
	w := boundWorld(t)
	a := w.join(newTNode(t), "10.0.0.1", true)
	b := w.join(newTNode(t), "10.0.0.2", true)
	places := func() int {
		w.srv.mu.Lock()
		defer w.srv.mu.Unlock()
		n := 0
		for _, c := range w.srv.perPair {
			n += c
		}
		return n
	}
	var open []interface{ Close() error }
	call := func() {
		t.Helper()
		st, err := a.dial(b)
		if err != nil {
			t.Fatalf("dial %d: %v", len(open)+1, err)
		}
		takeInbound(t, b)
		open = append(open, st)
	}
	call()
	call()
	// Only the caller's end closes; the other keeps its stream.
	_ = open[0].Close()
	waitFor(t, func() bool { return places() == 1 })
	call()
	if got := w.srv.ActiveCircuits(); got != 3 {
		t.Fatalf("circuits: %d, want 3", got)
	}
}

// Of the circuits that gave up their places a pair holds no more than its limit: closing one end
// and calling again does not open circuits without bound.
func TestNoMoreCircuitsGiveUpTheirPlaceThanTheLimit(t *testing.T) {
	w := boundWorld(t)
	limit := w.srv.cfg.Limits.PerPair
	var a, b Peer
	a.Node[0], b.Node[0] = 1, 2
	pair := pairKey{a.Node, b.Node}
	for range limit + 1 {
		w.srv.mu.Lock()
		w.srv.perPair[pair]++
		w.srv.mu.Unlock()
		w.srv.leavePair(&circuit{a: end{peer: a}, b: end{peer: b}})
	}
	w.srv.mu.Lock()
	defer w.srv.mu.Unlock()
	if w.srv.closing[pair] != limit || w.srv.perPair[pair] != 1 {
		t.Fatalf("closing %d, places %d, want %d and 1", w.srv.closing[pair], w.srv.perPair[pair], limit)
	}
}

// A circuit that gave up its place gives back, when it ends, what it holds then: neither count of
// the pair keeps anything.
func TestAnEndedClosingCircuitLeavesNoCountBehind(t *testing.T) {
	w := boundWorld(t)
	a := w.join(newTNode(t), "10.0.0.1", true)
	b := w.join(newTNode(t), "10.0.0.2", true)
	st, err := a.dial(b)
	if err != nil {
		t.Fatal(err)
	}
	in := takeInbound(t, b)
	closing := func() int {
		w.srv.mu.Lock()
		defer w.srv.mu.Unlock()
		return len(w.srv.closing)
	}
	_ = st.Close()
	waitFor(t, func() bool { return closing() == 1 })
	_ = in.Stream.Close()
	waitFor(t, func() bool { return w.srv.ActiveCircuits() == 0 })
	w.srv.mu.Lock()
	defer w.srv.mu.Unlock()
	if len(w.srv.closing) != 0 || len(w.srv.perPair) != 0 {
		t.Fatalf("left behind: closing %v, places %v", w.srv.closing, w.srv.perPair)
	}
}
