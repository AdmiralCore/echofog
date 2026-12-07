package node_test

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// A public relay this node has dialed is one of its own servers, to be remembered. The node on the
// other end of the same session has dialed nobody, and has none.
func TestOwnServersAreThePublicRelaysThisNodeDialed(t *testing.T) {
	t.Parallel()
	q := newCarrierQueue()
	relayNode := newTestNodeFull(t, cards.Visible, true, []carrier.Listener{q}, nil,
		func(c *cards.Config) { c.Role = objects.RoleServer; c.Flags |= objects.FlagRelay },
		func(c *node.Config) {
			c.Profile = node.Profile{Platform: node.PlatformServer, Roles: []node.Role{node.RoleRelay}}
		})
	a := newTestNode(t, cards.Hidden, false, nil, nil)
	relayNode.start(t)
	a.start(t)
	dialTo(t, a, relayNode, q)

	got := a.rt.OwnServers()
	if len(got) != 1 || got[[32]byte(relayNode.id.DeviceID)] != "relay" {
		t.Fatalf("the servers of the dialer: %v", got)
	}
	if other := relayNode.rt.OwnServers(); len(other) != 0 {
		t.Fatalf("the servers of the dialed one: %v", other)
	}
}

// The device of a person is not remembered, though it relays: its address is not for keeping.
func TestOwnServersHoldNoDeviceOfAPerson(t *testing.T) {
	t.Parallel()
	q := newCarrierQueue()
	friend := newTestNodeFull(t, cards.Visible, true, []carrier.Listener{q}, nil,
		func(c *cards.Config) { c.Flags |= objects.FlagRelay },
		func(c *node.Config) {
			c.Profile = node.Profile{Platform: node.PlatformDesktop, Roles: []node.Role{node.RoleRelay}}
		})
	a := newTestNode(t, cards.Hidden, false, nil, nil)
	friend.start(t)
	a.start(t)
	dialTo(t, a, friend, q)
	if got := a.rt.OwnServers(); len(got) != 0 {
		t.Fatalf("the servers of the dialer: %v", got)
	}
}
