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

// A circuit over the handshake places of its target waits for one; when none comes it is dropped
// and the target writes it in its journal.
func TestACircuitWaitsForAPlaceAndADroppedOneIsWritten(t *testing.T) {
	const wait = 2 * time.Second
	t.Cleanup(node.SetIncomingTimes(wait, 200*time.Millisecond)) // registered first: runs after the nodes closed
	r := newReachRelay(t, func(c *node.Config) {
		c.Profile = node.Profile{Platform: node.PlatformServer, Roles: []node.Role{node.RoleRelay}}
	})
	journal := &lockedBuffer{}
	member := func(vis cards.Visibility, log *lockedBuffer) *testNode {
		n := newTestNodeFull(t, vis, false, nil, nil, func(c *cards.Config) { c.Listeners = nil }, func(c *node.Config) {
			if log != nil {
				c.Log = slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelInfo}))
			}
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
	author := member(cards.Visible, journal)
	card := author.peerCard(t)
	dial := func(n *testNode) error {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _, err := n.rt.Session(ctx, author.id.DeviceID, node.DialOpt{Card: card, ViaRelay: true})
		return err
	}
	first, second := member(cards.Hidden, nil), member(cards.Hidden, nil)

	if n := node.IncomingPlaces(author.rt); n != 32 {
		t.Fatalf("%d handshake places for incoming circuits, want 32", n)
	}
	free := node.FillIncomingPlaces(author.rt)
	refused := make(chan error, 1)
	go func() { refused <- dial(first) }()
	// the circuit is at the target at once: half way through its wait nothing is dropped yet
	time.Sleep(wait / 2)
	if strings.Contains(journal.String(), "relay: incoming dropped") {
		t.Fatal("a circuit was dropped without its wait for a place")
	}
	if err := <-refused; err == nil {
		t.Fatal("a circuit was answered with no place for it")
	}
	waitFor(t, 5*time.Second, "the target writes the dropped circuit", func() bool {
		return strings.Contains(journal.String(), `msg="relay: incoming dropped" busy=1 declined=0 failed=0`)
	})

	released := make(chan struct{})
	go func() {
		defer close(released)
		time.Sleep(500 * time.Millisecond)
		free()
	}()
	if err := dial(second); err != nil {
		t.Fatalf("a circuit that got a place while it waited: %v", err)
	}
	<-released
}
