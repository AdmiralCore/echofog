package node_test

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/relay"
)

// reachWorld is an anchor and a node behind one public address, with a listener of its own.
func reachWorld(t *testing.T, open bool) (anchor, client *testNode, probe func(addr string) error) {
	t.Helper()
	anchor, client, probe, _ = reachWorldQ(t, open)
	return anchor, client, probe
}

// reachWorldQ also gives the listener of the anchor.
func reachWorldQ(t *testing.T, open bool) (anchor, client *testNode, probe func(addr string) error, qA *carrierQueue) {
	t.Helper()
	qA, qC := newCarrierQueue(), newCarrierQueue()
	anchor = newTestNodeWith(t, cards.Visible, true, []carrier.Listener{qA}, nil, func(c *node.Config) {
		c.Profile = node.Profile{Platform: node.PlatformServer, Roles: []node.Role{node.RoleRelay}}
	})
	client = newTestNodeWith(t, cards.Visible, false, []carrier.Listener{qC}, nil, func(c *node.Config) {
		c.MailboxRelays = func() [][32]byte { return [][32]byte{[32]byte(anchor.id.DeviceID)} }
	})
	anchor.start(t)
	client.start(t)
	node.SetReachHooks(anchor.rt, netip.MustParseAddrPort("9.9.9.7:50000"), func(netip.AddrPort) node.DialOpt {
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
	}, qA
}

func TestAnAnchorReachesTheNodeBackAndSignsIt(t *testing.T) {
	t.Parallel()
	_, _, probe := reachWorld(t, true)
	if err := probe("9.9.9.7:4433"); err != nil {
		t.Fatal(err)
	}
}

func TestAClosedPortIsNotReached(t *testing.T) {
	t.Parallel()
	_, _, probe := reachWorld(t, false)
	if err := probe("9.9.9.7:4433"); !errors.Is(err, node.ErrNotReached) {
		t.Fatalf("%v", err)
	}
}

func TestAPrivateAddressIsNotProbed(t *testing.T) {
	t.Parallel()
	_, _, probe := reachWorld(t, true)
	if err := probe("192.168.1.7:4433"); err == nil || errors.Is(err, node.ErrNotReached) {
		t.Fatalf("%v", err)
	}
}

// withAddress gives the client of a reachWorld its public address and the way to its one anchor.
func withAddress(t *testing.T, anchor, client *testNode, qA *carrierQueue) {
	t.Helper()
	obs := node.ObserverOf(client.rt)
	obs.Observe(observation(1, "198.51.100.1", "9.9.9.7:4000"))
	obs.Observe(observation(2, "192.0.2.9", "9.9.9.7:4000"))
	card := anchor.publicCard(t)
	node.SetMailboxClientOpts(client.rt, func([32]byte) node.DialOpt {
		pair := memcarrier.NewQUIC()
		qA.push(pair.Server)
		return node.DialOpt{Card: card, Carrier: pair.Client}
	})
}

func selfCheck(client *testNode, alwaysOn bool) node.SelfCheckResult {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return client.rt.VolunteerSelfCheck(ctx, alwaysOn)
}

// The check and then turning the role on, which checks again, with one anchor that probes a node
// once in ten minutes: the signed answer it gave counts for the second check.
func TestTheRoleIsTurnedOnAfterACheckWithOneAnchor(t *testing.T) {
	t.Parallel()
	anchor, client, _, qA := reachWorldQ(t, true)
	withAddress(t, anchor, client, qA)
	if res := selfCheck(client, false); res.Offer || !slices.Equal(res.Failed, []string{node.CheckAlwaysOn}) {
		t.Fatalf("check: %+v", res)
	}
	for range 2 {
		if res := selfCheck(client, true); !res.Offer {
			t.Fatalf("turning on: %+v", res)
		}
	}
}

// An anchor that will not probe yet says nothing about the port: the answer is when to ask again.
func TestARefusalForTheRateIsAWaitNotAClosedPort(t *testing.T) {
	t.Parallel()
	anchor, client, probe, qA := reachWorldQ(t, true)
	withAddress(t, anchor, client, qA)
	if err := probe("9.9.9.7:4430"); err != nil {
		t.Fatal(err)
	}
	res := selfCheck(client, true) // the node keeps nothing of a probe made past its self-check
	if res.Offer || res.RetryIn <= 8*time.Minute || res.RetryIn > relay.ProbeEvery {
		t.Fatalf("%+v", res)
	}
}

// A result signed by anyone but the anchor asked does not pass the self-check.
func TestAForeignSignatureFailsTheSelfCheck(t *testing.T) {
	t.Parallel()
	anchor, _, probe := reachWorld(t, true)
	other, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Destroy)
	node.SetReachSigner(anchor.rt, other.Device.Sign)
	res := node.SelfCheck(context.Background(), node.SelfCheckInput{Public: netip.MustParseAddr("9.9.9.7"), PortOpen: true, AlwaysOn: true,
		Outside: func(context.Context) error { return probe("9.9.9.7:4433") }})
	if res.Offer || len(res.Failed) != 1 || res.Failed[0] != node.CheckOutside {
		t.Fatalf("%+v", res)
	}
}
