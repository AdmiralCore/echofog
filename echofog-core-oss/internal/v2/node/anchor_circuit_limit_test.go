package node_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// An anchor keeps the number of circuits its operator set for one session; the one over it is
// written in the journal of who asked and counted by the anchor, with no address in the line.
func TestACircuitOverTheAnchorsLimitIsWritten(t *testing.T) {
	t.Parallel()
	r := newReachRelay(t, func(c *node.Config) {
		c.Profile = node.Profile{Platform: node.PlatformServer, Roles: []node.Role{node.RoleRelay}}
		c.RelayPerSession = 1
	})
	journal := &lockedBuffer{}
	member := func(vis cards.Visibility) *testNode {
		n := newTestNodeFull(t, vis, false, nil, nil, func(c *cards.Config) { c.Listeners = nil }, func(c *node.Config) {
			c.Log = slog.New(slog.NewTextHandler(journal, &slog.HandlerOptions{Level: slog.LevelInfo}))
		})
		n.start(t)
		pair := memcarrier.NewQUIC()
		r.queue.push(pair.Server)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		before := len(r.rt.Status().Sessions)
		if _, _, err := n.rt.Session(ctx, r.id.DeviceID, node.DialOpt{Card: r.peerCard(t), Carrier: pair.Client}); err != nil {
			t.Fatalf("join the anchor: %v", err)
		}
		waitFor(t, 10*time.Second, "the anchor holds the session", func() bool { return len(r.rt.Status().Sessions) > before })
		return n
	}
	author := member(cards.Visible)
	card := author.peerCard(t)
	dial := func(n *testNode) error {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _, err := n.rt.Session(ctx, author.id.DeviceID, node.DialOpt{Card: card, ViaRelay: true})
		return err
	}
	if err := dial(member(cards.Hidden)); err != nil {
		t.Fatalf("the first circuit: %v", err)
	}
	if err := dial(member(cards.Hidden)); err == nil {
		t.Fatal("a circuit over the limit of the anchor was given")
	}
	// the relay has room in all: only the full node is refused
	other := member(cards.Visible)
	card2, third := other.peerCard(t), member(cards.Hidden)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, _, err := third.rt.Session(ctx, other.id.DeviceID, node.DialOpt{Card: card2, ViaRelay: true}); err != nil {
		t.Fatalf("a circuit to another node: %v", err)
	}
	if n := r.rt.RelayStats().TargetFull.Load(); n == 0 {
		t.Fatal("the anchor did not count a full target")
	}
	out := journal.String()
	if !strings.Contains(out, "relay: circuit refused") || !strings.Contains(out, "reason=unavailable") {
		t.Fatalf("the journal does not tell of the refusal: %s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "relay: circuit refused") && strings.Contains(line, author.id.NodeID.String()) {
			t.Fatalf("the line carries the whole node: %s", line)
		}
	}
}
