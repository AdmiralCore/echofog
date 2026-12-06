package node_test

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// A list older than the one in force is left out, and the journal says so: one line a minute, with
// the seq of both lists and nothing else of them. The same seq is an ordinary start and is silent.
func TestAStaleAnchorListIsSaidInTheJournalOnceAMinute(t *testing.T) {
	journal := &lockedBuffer{}
	n := newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
		c.Log = slog.New(slog.NewTextHandler(journal, &slog.HandlerOptions{Level: slog.LevelInfo}))
	})
	n.start(t)
	if ok, err := n.rt.ApplyAnchorList(5, nil); err != nil || !ok {
		t.Fatalf("apply: %v %v", ok, err)
	}
	if strings.Contains(journal.String(), "anchor: list not newer") {
		t.Fatalf("a newer list was reported as stale:\n%s", journal.String())
	}
	for _, seq := range []uint64{5, 3, 4} { // the same, then two older ones
		if ok, err := n.rt.ApplyAnchorList(seq, nil); err != nil || ok {
			t.Fatalf("seq %d applied over 5: %v", seq, err)
		}
	}
	lines := 0
	for _, l := range strings.Split(journal.String(), "\n") {
		if !strings.Contains(l, "anchor: list not newer") {
			continue
		}
		lines++
		if !strings.Contains(l, "seq=3") || !strings.Contains(l, "held=5") {
			t.Errorf("no seq of both lists: %s", l)
		}
	}
	if lines != 1 {
		t.Fatalf("%d lines in a minute, want 1:\n%s", lines, journal.String())
	}
}
