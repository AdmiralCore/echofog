package node_test

import (
	"slices"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// The networks seen are kept with the choice: after a restart the anchors of one network are not taken for
// different ones and learnt anew, so the choice does not move.
func TestTheChoiceStaysOverARestartThatForgetsTheSessions(t *testing.T) {
	t.Parallel()
	w := newAnchorWorld(8, each)
	var kv store.KV = newTestNode(t, cards.Hidden, false, nil, nil).store.Store("v2/test/anchornets")
	// run chooses over and over, with a session to every anchor chosen showing that all are in one network
	run := func() (sets [][][32]byte) {
		seen := map[[32]byte]string{}
		c := node.NewAnchorChooser(node.AnchorChooserConfig{Account: anchorID(1), KV: kv,
			Pool: func() []node.AnchorCandidate { return w.pool }, Now: func() time.Time { return w.now },
			Seen: func(id [32]byte) string { return seen[id] }})
		for range 2 * len(w.pool) {
			got := c.Choose()
			for _, id := range got {
				seen[id] = "10.1.0.0/16"
			}
			sets = append(sets, got)
		}
		return sets
	}
	before := run()
	settled := before[len(before)-1]
	w.now = w.now.Add(time.Hour)
	for i, got := range run() {
		if !slices.Equal(got, settled) {
			t.Fatalf("choice %d after the restart: %x, it was %x", i, got, settled)
		}
	}
}
