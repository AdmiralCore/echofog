package node_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	objpb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// A relay of the signed anchor list need not have a card in the entry list. No address a link writes
// beside its ID is dialed even then: its card is the one held or found in the DHT, and with none the
// relay is not used.
func TestAListedAnchorIsNotAskedAtTheAddressesOfALink(t *testing.T) {
	relay := newReachRelay(t, nil)
	card := relay.peerCard(t)
	guest := reachClientWith(t, nil)
	var asked []string
	guest.rt.OnAnchorDialForTest(func(b node.BootstrapTarget) { asked = append(asked, b.Addr.GetHost()) })
	signed := node.SignedAnchor{Node: card.NodeID, HS: [32]byte(card.Body.GetHsKey()[1:]),
		Addrs: []node.BootstrapTarget{{Addr: &objpb.Addr{Suite: 1, Host: "198.51.100.7", Port: 443, Mask: 1}}}}
	if _, err := guest.rt.ApplyAnchorList(1, []node.SignedAnchor{signed}); err != nil {
		t.Fatal(err)
	}
	var found []*objects.Card
	node.SetAnchorLookup(guest.rt, func(context.Context, [32]byte) ([]*objects.Card, error) { return found, nil })
	forged := objects.Anchor{Node: card.NodeID, HS: [32]byte{1}, MaskKey: [32]byte{2},
		Addrs: []*objpb.Addr{{Suite: 1, Host: "192.0.2.1", Port: 443, Mask: 1}}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := guest.rt.AnchorCardForTest(ctx, forged); err == nil {
		t.Fatal("a card from nowhere")
	}
	guest.rt.FetchAnchorCardForTest(ctx, forged)
	found = []*objects.Card{card}
	got, err := guest.rt.AnchorCardForTest(ctx, forged)
	if err != nil || got.DeviceID != card.DeviceID {
		t.Fatalf("the card of the DHT: %v", err)
	}
	if len(asked) != 0 {
		t.Fatalf("asked at %v", asked)
	}
}
