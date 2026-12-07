package node_test

import (
	"slices"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/node"
)

// netWorld is a pool of anchors named by the network each one is in.
func netWorld(nets ...string) (*anchorWorld, map[[32]byte]string) {
	w := newAnchorWorld(len(nets), each)
	of := map[[32]byte]string{}
	for i := range w.pool {
		w.pool[i].Nets = nets[i]
		of[w.pool[i].ID] = nets[i]
	}
	return w, of
}

func TestAnchorsAreOfDifferentNetworks(t *testing.T) {
	w, of := netWorld("10.1.0.0/16", "10.1.0.0/16", "10.1.0.0/16", "10.2.0.0/16", "10.3.0.0/16")
	for account := range byte(30) {
		c := w.chooser(account)
		got := c.Choose()
		if len(got) != 2 || of[got[0]] == of[got[1]] || !c.Diverse() {
			t.Fatalf("account %d: %q %q, diverse %v", account, of[got[0]], of[got[1]], c.Diverse())
		}
	}
}

// One network is better than one anchor, and it is said; a candidate of another network takes the place of one of
// the two, the other stays.
func TestAnchorsOfOneNetworkUntilThereIsAnother(t *testing.T) {
	for account := range byte(10) {
		w, _ := netWorld("10.1.0.0/16", "10.1.0.0/16")
		c := w.chooser(account)
		first := c.Choose()
		if len(first) != 2 || c.Diverse() {
			t.Fatalf("%d chosen, diverse %v", len(first), c.Diverse())
		}
		other := node.AnchorCandidate{ID: anchorID(150), Nets: "10.2.0.0/16"}
		w.pool = append(w.pool, other)
		next := c.Choose()
		if len(next) != 2 || !slices.Contains(next, other.ID) || !slices.Contains(next, first[0]) || !c.Diverse() {
			t.Fatalf("account %d: %x after %x, diverse %v", account, next, first, c.Diverse())
		}
	}
}
