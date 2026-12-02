package node

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/relay"
)

// A DGRAM_ATTACH names the circuit the node opened for exactly that path: the right circuit with another
// path's ID, and another circuit with the right path's ID, are not it.
func TestDgramOutNamesOnlyItsOwnCircuitAndPath(t *testing.T) {
	c1, c2 := &relay.Circuit{}, &relay.Circuit{}
	o := &dgOut{circ: c1, pathID: 7}
	for name, tc := range map[string]struct {
		circ *relay.Circuit
		path uint64
		want bool
	}{
		"its own circuit and path":         {c1, 7, true},
		"its circuit, another path":        {c1, 8, false},
		"another circuit of the session":   {c2, 7, false},
		"another circuit and another path": {c2, 8, false},
	} {
		if got := o.names(tc.circ, tc.path); got != tc.want {
			t.Errorf("%s: names = %v, want %v", name, got, tc.want)
		}
	}
}

// A node holds one unnamed datagram circuit per source: a later offer from the same node replaces the
// earlier one, and an offer from another node leaves it be.
func TestHeldDatagramCircuitsAreOnePerSource(t *testing.T) {
	d := newDgramState()
	mk := func(src byte) *dgHeld {
		h := &dgHeld{source: [32]byte{src}}
		h.timer = time.NewTimer(time.Hour)
		return h
	}
	first, other, second := mk(1), mk(2), mk(1)
	if r := d.putHeld(dgHeldKey{cid: 1}, first); len(r) != 0 {
		t.Fatalf("replaced %d on the first offer", len(r))
	}
	if r := d.putHeld(dgHeldKey{cid: 2}, other); len(r) != 0 {
		t.Fatalf("an offer from another source replaced %d", len(r))
	}
	r := d.putHeld(dgHeldKey{cid: 3}, second)
	if len(r) != 1 || r[0] != first {
		t.Fatalf("replaced %v, want the first offer of the same source", r)
	}
	if len(d.held) != 2 || d.held[dgHeldKey{cid: 3}] != second || d.held[dgHeldKey{cid: 2}] != other {
		t.Fatalf("held %v", d.held)
	}
}
