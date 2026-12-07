package node_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// A messenger node and its relay announce both features of reach: PASS_GRANT (0x0014) and the bound
// rendezvous (0x0015), so a session between them negotiates both, on either side.
func TestReachFeaturesAreNegotiatedWithARelay(t *testing.T) {
	t.Parallel()
	queue := newCarrierQueue()
	relayNode := newTestNodeWith(t, cards.Visible, true, []carrier.Listener{queue}, nil, func(c *node.Config) {
		c.Profile.Roles = []node.Role{node.RoleRelay}
		c.Chat = true
	})
	client := newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) { c.Chat = true })
	relayNode.start(t)
	client.start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pair := memcarrier.NewQUIC()
	queue.push(pair.Server)
	_, sess, err := client.rt.Session(ctx, relayNode.id.DeviceID, node.DialOpt{Card: relayNode.peerCard(t), Carrier: pair.Client})
	if err != nil {
		t.Fatalf("Session: %v", err)
	}
	waitFor(t, 10*time.Second, "the relay holds the session", func() bool { return len(relayNode.rt.Status().Sessions) == 1 })
	for name, id := range map[string]uint16{"reach": frame.FeatureReach, "bound-rendezvous": frame.FeatureBoundRendezvous} {
		if !sess.HasFeature(id) {
			t.Errorf("the session of the client has no %s (%#04x)", name, id)
		}
	}
}
