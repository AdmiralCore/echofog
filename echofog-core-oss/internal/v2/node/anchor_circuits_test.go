package node_test

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// Forty members of a space with a session of their own reach its author through the author's
// anchor at the same time: every one of them gets a circuit.
func TestFortySendersReachOneNodeThroughItsAnchor(t *testing.T) {
	t.Parallel()
	r := newReachRelay(t, func(c *node.Config) {
		c.Profile = node.Profile{Platform: node.PlatformServer, Roles: []node.Role{node.RoleRelay}}
	})
	member := func(i int, vis cards.Visibility) *testNode {
		n := newTestNodeFull(t, vis, false, nil, nil, func(c *cards.Config) { c.Listeners = nil }, nil)
		n.start(t)
		pair := memcarrier.NewQUIC()
		// the anchor sees each at an address of its own: the limit per address is not what is met here
		r.queue.push(carrierFrom{Carrier: pair.Server, from: netip.AddrPortFrom(netip.AddrFrom4([4]byte{203, 0, 113, byte(i + 1)}), 4000)})
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		before := len(r.rt.Status().Sessions)
		if _, _, err := n.rt.Session(ctx, r.id.DeviceID, node.DialOpt{Card: r.peerCard(t), Carrier: pair.Client}); err != nil {
			t.Fatalf("member %d joins the anchor: %v", i, err)
		}
		waitFor(t, 10*time.Second, "the anchor holds the session", func() bool { return len(r.rt.Status().Sessions) > before })
		return n
	}
	author := member(0, cards.Visible)
	card := author.peerCard(t)
	reached := 0
	var first error
	for i := 1; i <= 40; i++ {
		n := member(i, cards.Hidden)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_, _, err := n.rt.Session(ctx, author.id.DeviceID, node.DialOpt{Card: card, ViaRelay: true})
		cancel()
		switch {
		case err == nil:
			reached++
		case first == nil:
			first = err
		}
	}
	st := r.rt.RelayStats()
	if reached != 40 {
		t.Fatalf("%d of 40 reached the author (circuits %d, refused %d, limit %d): %v",
			reached, st.Circuits.Load(), st.Refused.Load(), st.LimitRefused.Load(), first)
	}
}
