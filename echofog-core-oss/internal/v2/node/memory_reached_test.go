package node_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// A node met through a relay has not seen the address of this one. It is not one to remember: a remembered node is
// dialed directly, also under a relay-only route.
func TestARelayedSessionGivesNoCardToRemember(t *testing.T) {
	if testing.Short() {
		t.Skip("takes real seconds")
	}
	var dials, ownerDials atomic.Int32
	relay := newReachRelay(t, nil)
	owner, guest := closedClient(t, &ownerDials, func(string) {}), closedClient(t, &dials, func(string) {})
	owner.rt.SetCallRoute(route.Relay)
	guest.rt.SetCallRoute(route.Relay)
	owner.join(t, relay)
	guest.join(t, relay)

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	link, _, err := owner.rt.ReachLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	card, secret := openLink(t, link)
	if _, _, err := guest.rt.Session(ctx, owner.id.DeviceID, node.DialOpt{Card: card, AccessSecret: secret, Explicit: true}); err != nil {
		t.Fatalf("dial through a relay: %v", err)
	}
	if _, ok := guest.rt.ReachedCard(owner.id.DeviceID); ok {
		t.Error("a node met through a relay may be remembered")
	}
	if c, ok := guest.rt.ReachedCard(relay.id.DeviceID); !ok || c.DeviceID != [32]byte(relay.id.DeviceID) {
		t.Error("the node dialed directly gives no card")
	}
}
