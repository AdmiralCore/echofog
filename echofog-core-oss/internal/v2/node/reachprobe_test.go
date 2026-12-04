package node_test

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// reachWorld is an anchor and a node behind one public address, with a listener of its own.
func reachWorld(t *testing.T, open bool) (anchor, client *testNode, probe func(addr string) error) {
	t.Helper()
	qA, qC := newCarrierQueue(), newCarrierQueue()
	anchor = newTestNodeWith(t, cards.Visible, true, []carrier.Listener{qA}, nil, func(c *node.Config) {
		c.Profile = node.Profile{Platform: node.PlatformServer, Roles: []node.Role{node.RoleRelay}}
	})
	client = newTestNode(t, cards.Visible, false, []carrier.Listener{qC}, nil)
	anchor.start(t)
	client.start(t)
	node.SetReachHooks(anchor.rt, netip.MustParseAddrPort("198.51.100.7:50000"), func(netip.AddrPort) node.DialOpt {
		if !open {
			return node.DialOpt{CarrierFunc: func(context.Context) (mux.Carrier, error) { return nil, errors.New("closed") }}
		}
		pair := memcarrier.NewQUIC()
		qC.push(pair.Server)
		return node.DialOpt{Carrier: pair.Client}
	})
	return anchor, client, func(addr string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		pair := memcarrier.NewQUIC()
		qA.push(pair.Server)
		return client.rt.ProbeReach(ctx, anchor.id.DeviceID, netip.MustParseAddrPort(addr),
			node.DialOpt{Card: anchor.publicCard(t), Carrier: pair.Client})
	}
}

func TestAnAnchorReachesTheNodeBackAndSignsIt(t *testing.T) {
	_, _, probe := reachWorld(t, true)
	if err := probe("198.51.100.7:4433"); err != nil {
		t.Fatal(err)
	}
}

func TestAClosedPortIsNotReached(t *testing.T) {
	_, _, probe := reachWorld(t, false)
	if err := probe("198.51.100.7:4433"); !errors.Is(err, node.ErrNotReached) {
		t.Fatalf("%v", err)
	}
}

func TestAPrivateAddressIsNotProbed(t *testing.T) {
	_, _, probe := reachWorld(t, true)
	if err := probe("192.168.1.7:4433"); err == nil || errors.Is(err, node.ErrNotReached) {
		t.Fatalf("%v", err)
	}
}

// A result signed by anyone but the anchor asked does not pass the self-check.
func TestAForeignSignatureFailsTheSelfCheck(t *testing.T) {
	anchor, _, probe := reachWorld(t, true)
	other, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Destroy)
	node.SetReachSigner(anchor.rt, other.Device.Sign)
	res := node.SelfCheck(context.Background(), node.SelfCheckInput{Public: netip.MustParseAddr("198.51.100.7"), PortOpen: true, AlwaysOn: true,
		Outside: func(context.Context) error { return probe("198.51.100.7:4433") }})
	if res.Offer || len(res.Failed) != 1 || res.Failed[0] != node.CheckOutside {
		t.Fatalf("%+v", res)
	}
}
