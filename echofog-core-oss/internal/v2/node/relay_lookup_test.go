package node_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// A relay has two sessions of one account: the live one of a device, and the one of another device
// of the account whose path is gone, kept until it is swept (RESTORED-FLAKE-1b). What the relay
// picks for the account goes through its real directory, from the sessions of its table, which is a
// map: the session that has a path wins, however often the map is walked and in whatever order.
func TestRelayDirectoryPicksTheSessionOfAnAccountThatHasAPath(t *testing.T) {
	live, err := identity.NewThrowawaySeeds()
	if err != nil {
		t.Fatal(err)
	}
	stale, err := identity.NewThrowawaySeeds()
	if err != nil {
		t.Fatal(err)
	}
	stale.Account = live.Account // another device of the same account

	rq := newCarrierQueue()
	r := newTestNodeFull(t, cards.Visible, false, []carrier.Listener{rq}, nil, relayRoleCards, func(c *node.Config) {
		c.Profile = node.Profile{Platform: node.PlatformServer, Roles: []node.Role{node.RoleRelay}}
	})
	r.start(t)

	oldIdentity, oldSeq := newIdentity, listSeq
	defer func() { newIdentity, listSeq = oldIdentity, oldSeq }()
	device := func(s identity.ThrowawaySeeds, seq uint64) *testNode {
		newIdentity = func() (*identity.Throwaway, error) { return identity.ThrowawayFromSeeds(s) }
		listSeq = seq
		n := newTestNodeFull(t, cards.Hidden, false, nil, nil, nil, nil)
		n.start(t)
		return n
	}
	join := func(n *testNode) *memcarrier.Pair {
		pair := memcarrier.NewQUIC()
		rq.push(pair.Server)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, _, err := n.rt.Session(ctx, r.id.DeviceID, node.DialOpt{Card: r.peerCard(t), Carrier: pair.Client}); err != nil {
			t.Fatalf("join the relay: %v", err)
		}
		return pair
	}

	first := device(live, 1)
	join(first)
	time.Sleep(300 * time.Millisecond) // the live session is the one that was active earlier
	second := device(stale, 2)
	if first.id.NodeID != second.id.NodeID {
		t.Fatal("the two devices are not one account")
	}
	lost := join(second)

	// sessions is what the relay holds of the account: with a path and without one
	sessions := func() (withPath, without int) {
		for _, s := range r.rt.Status().Sessions {
			switch {
			case s.Node != first.id.NodeID:
			case len(s.Paths) > 0:
				withPath++
			default:
				without++
			}
		}
		return withPath, without
	}
	// The dial is done on the dialer's side first: a path closed before the relay has the session leaves it with none.
	waitFor(t, 20*time.Second, "the relay has both sessions of the account", func() bool {
		withPath, _ := sessions()
		return withPath == 2
	})
	_ = lost.Client.Close() // the path of the second goes without a word; its session stays

	waitFor(t, 20*time.Second, "the relay has a session of the account without a path beside the live one", func() bool {
		withPath, without := sessions()
		return withPath == 1 && without == 1
	})
	// The table is walked in a different order every time, so many rounds are many orders.
	for i := 0; i < 300; i++ {
		got, ok := r.rt.RelayTargetForTest(first.id.NodeID)
		if !ok {
			t.Fatal("the relay has no target for the account")
		}
		if got != first.id.DeviceID {
			t.Fatalf("round %d: the relay invites the device that has no path (%x), not the live one", i, got[:4])
		}
	}
}
