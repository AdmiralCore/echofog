package node

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/session"
)

func TestTheNetworksOfAnAnchor(t *testing.T) {
	card := &objects.Card{Body: &pb.NodeCard{}}
	for _, host := range []string{"198.18.7.1", "198.18.200.9", "::ffff:203.0.113.5", "2a01:4f8:1:2::3", "192.168.1.5", "127.0.0.1", "relay.example"} {
		card.Body.Addrs = append(card.Body.Addrs, &pb.Addr{Host: host})
	}
	// each once, sorted; what is not a public address says nothing
	if got := anchorNets(card); got != "198.18.0.0/16 203.0.0.0/16 2a01:4f8::/32" {
		t.Fatalf("%q", got)
	}
}

// A configured relay is compared by the network its card names, like an anchor of the list.
func TestAConfiguredRelayHasTheNetworkOfItsCard(t *testing.T) {
	r, _, card := dialedCard(t, objects.RoleServer, objects.FlagMailbox, objects.ScopePublic)
	r.anchorBook.loaded = true // no signed list
	r.keepAnchorCard(&session.Established{Role: session.RoleInitiator}, card)
	pool := r.anchorPool(func() []AnchorCandidate { return []AnchorCandidate{{ID: card.DeviceID}} })()
	if len(pool) != 1 || pool[0].Nets != "203.0.0.0/16" {
		t.Fatalf("%+v", pool)
	}
}
