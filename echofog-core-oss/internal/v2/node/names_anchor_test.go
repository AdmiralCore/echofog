package node_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	objpb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// Whoever publishes a link can write any address beside the node ID of a relay of the signed list
// (SEC-REVIEW-NAMES 1). Such a relay is reached by the card of the list; that address sees nobody.
func TestReachCannotNameAnAddressOfItsOwnForAListedRelay(t *testing.T) {
	var dials atomic.Int32
	relay := newReachRelay(t, nil)
	card := relay.peerCard(t)
	guest := reachClientWith(t, func(c *node.Config) {
		c.ListedRelay = func(n [32]byte) *objects.Card {
			if n == card.NodeID {
				return card
			}
			return nil
		}
	})
	guest.rt.OnAnchorDialForTest(func(node.BootstrapTarget) { dials.Add(1) })
	forged := objects.Anchor{Node: card.NodeID, HS: [32]byte{1}, MaskKey: [32]byte{2},
		Addrs: []*objpb.Addr{{Suite: 1, Host: "192.0.2.1", Port: 443, Mask: 1}}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	got, err := guest.rt.AnchorCardForTest(ctx, forged)
	if err != nil || got.DeviceID != card.DeviceID {
		t.Fatalf("the relay of the list: %v", err)
	}
	guest.rt.FetchAnchorCardForTest(ctx, forged)
	if n := dials.Load(); n != 0 {
		t.Fatalf("%d dials to an address the link named", n)
	}
}
