package node

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/relay"
)

// A DGRAM_ATTACH names the circuit the node opened for exactly that path: the right circuit with another
// path's ID, and another circuit with the right path's ID, are not it.
func TestDgramOutNamesOnlyItsOwnCircuitAndPath(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

// What a DGRAM_ATTACH takes out of the table of circuits this node opened: only the one it names, by session, cid,
// circuit and path together; whatever else it names leaves the table as it was.
func TestTakeOutTakesOnlyTheCircuitTheFrameNames(t *testing.T) {
	t.Parallel()
	d := newDgramState()
	sess, other := &mux.Session{}, &mux.Session{}
	c1, c2 := &relay.Circuit{}, &relay.Circuit{}
	o := &dgOut{circ: c1, pathID: 7}
	d.out[dgOutKey{sess, 5}] = o
	for name, tc := range map[string]struct {
		sess *mux.Session
		circ *relay.Circuit
		a    frame.DgramAttach
	}{
		"right circuit, another path":    {sess, c1, frame.DgramAttach{PathID: 8, CID: 5}},
		"right path id, another circuit": {sess, c2, frame.DgramAttach{PathID: 7, CID: 5}},
		"another cid":                    {sess, c1, frame.DgramAttach{PathID: 7, CID: 6}},
		"another session's frame":        {other, c1, frame.DgramAttach{PathID: 7, CID: 5}},
	} {
		if got := d.takeOut(tc.sess, tc.circ, tc.a); got != nil {
			t.Errorf("%s: took the circuit out", name)
		}
		if d.out[dgOutKey{sess, 5}] != o {
			t.Fatalf("%s: the circuit left the table", name)
		}
	}
	if got := d.takeOut(sess, c1, frame.DgramAttach{PathID: 7, CID: 5}); got != o {
		t.Fatal("the frame that names the circuit did not take it")
	}
	if len(d.out) != 0 {
		t.Fatal("a circuit taken is still in the table")
	}
	if got := d.takeOut(sess, c1, frame.DgramAttach{PathID: 7, CID: 5}); got != nil {
		t.Fatal("a circuit was taken twice")
	}
}

// The held circuit goes to the frame of the node it was held for, over the relay that offered it, once.
func TestTakeHeldTakesOnlyForItsSourceAndRelay(t *testing.T) {
	t.Parallel()
	d := newDgramState()
	c, foreign := &relay.Circuit{}, &relay.Circuit{}
	c.SetRelayDevice([32]byte{0xAA})
	foreign.SetRelayDevice([32]byte{0xBB})
	h := &dgHeld{source: [32]byte{1}}
	d.held[dgHeldKey{relay: [32]byte{0xAA}, cid: 9}] = h
	if got := d.takeHeld(foreign, [32]byte{1}, frame.DgramAttach{CID: 9}); got != nil {
		t.Fatal("a frame over another relay's circuit took a circuit that relay did not offer")
	}
	if got := d.takeHeld(c, [32]byte{2}, frame.DgramAttach{CID: 9}); got != nil {
		t.Fatal("another node took a circuit held for a source")
	}
	if got := d.takeHeld(c, [32]byte{1}, frame.DgramAttach{CID: 10}); got != nil {
		t.Fatal("a cid that was not offered took a circuit")
	}
	if d.held[dgHeldKey{relay: [32]byte{0xAA}, cid: 9}] != h {
		t.Fatal("a refused frame removed the held circuit")
	}
	if got := d.takeHeld(c, [32]byte{1}, frame.DgramAttach{CID: 9}); got != h {
		t.Fatal("its source did not take it")
	}
	if got := d.takeHeld(c, [32]byte{1}, frame.DgramAttach{CID: 9}); got != nil {
		t.Fatal("a held circuit was taken twice")
	}
}
