package node_test

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	objpb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// A relay of the signed anchor list need not have a card in the entry list. The addresses a link
// writes beside its ID are not dialed even then: the card is asked at the addresses the anchor list
// itself signs.
func TestAListedAnchorIsNotAskedAtTheAddressesOfALink(t *testing.T) {
	var asked []string
	guest := reachClientWith(t, nil)
	guest.rt.OnAnchorDialForTest(func(b node.BootstrapTarget) { asked = append(asked, b.Addr.GetHost()) })
	signed := node.SignedAnchor{Node: [32]byte{7}, HS: [32]byte{8},
		Addrs: []node.BootstrapTarget{{Addr: &objpb.Addr{Suite: 1, Host: "198.51.100.7", Port: 443, Mask: 1}}}}
	if _, err := guest.rt.ApplyAnchorList(1, []node.SignedAnchor{signed}); err != nil {
		t.Fatal(err)
	}
	forged := objects.Anchor{Node: signed.Node, HS: [32]byte{1}, MaskKey: [32]byte{2},
		Addrs: []*objpb.Addr{{Suite: 1, Host: netip.MustParseAddr("192.0.2.1").String(), Port: 443, Mask: 1}}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, _ = guest.rt.AnchorCardForTest(ctx, forged)
	guest.rt.FetchAnchorCardForTest(ctx, forged)
	if len(asked) != 2 || asked[0] != "198.51.100.7" || asked[1] != "198.51.100.7" {
		t.Fatalf("asked at %v, want the address of the anchor list on both ways", asked)
	}
}
