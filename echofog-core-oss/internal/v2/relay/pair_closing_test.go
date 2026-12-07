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
	_ = open[1].Close()
	waitFor(t, func() bool { return places() == 1 })
	call()
	// Two are closing already: a third closed end keeps its place.
	_ = open[2].Close()
	_ = open[3].Close()
	if got := w.srv.ActiveCircuits(); got != 4 || places() != 2 {
		t.Fatalf("circuits %d, places %d, want 4 and 2", got, places())
	}
}
