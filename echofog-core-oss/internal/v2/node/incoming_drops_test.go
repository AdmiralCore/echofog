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

// The relay gives up on a target after 1 to 4 s (services.md section 6.3), so a circuit does not
// wait for a place longer than the shortest of that: when a place comes later, the circuit is gone
// from the queue and is not answered into nothing.
func TestACircuitItsRelayGaveUpOnIsNotAnswered(t *testing.T) {
	t.Cleanup(node.SetIncomingDropsEvery(200 * time.Millisecond))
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
	sender := member(cards.Hidden, nil)

	free := node.FillIncomingPlaces(author.rt)
	released := make(chan struct{})
	go func() {
		defer close(released)
		time.Sleep(1500 * time.Millisecond) // past the wait, within the longest deadline of the relay
		free()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, _, err := sender.rt.Session(ctx, author.id.DeviceID, node.DialOpt{Card: card, ViaRelay: true})
	<-released
	if err == nil {
		t.Fatal("a circuit that waited past the shortest deadline of its relay was answered")
	}
	waitFor(t, 5*time.Second, "the target writes the circuit as dropped for want of a place", func() bool {
		return strings.Contains(journal.String(), `msg="relay: incoming dropped" busy=1 declined=0 failed=0`)
	})
	time.Sleep(time.Second)
	if out := journal.String(); strings.Contains(out, "failed=1") {
		t.Fatalf("the circuit was answered after its relay gave up: %s", out)
	}
}
