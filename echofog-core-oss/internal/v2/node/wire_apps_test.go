package node_test

import (
	"context"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// The applications list observed-addr: the node they dial tells them the address it sees them at.
func TestAppFeaturesGetTheObservedAddress(t *testing.T) {
	t.Parallel()
	if got := node.AppFeatures(); !slices.Equal(got, []uint32{uint32(frame.FeatureObservedAddr), uint32(frame.FeatureCardPush), uint32(frame.FeatureRelayDatagram)}) {
		t.Fatalf("application features %v, want observed-addr, card-push and relay-datagram", got)
	}
	features := func(c *node.Config) { c.Features = node.AppFeatures() }
	server := netip.MustParseAddrPort("9.9.9.9:4430")
	client := netip.MustParseAddrPort("8.8.4.4:50000")
	q := newCarrierQueue()
	srv := newTestNodeFull(t, cards.Visible, false, []carrier.Listener{q}, nil, publicListener("9.9.9.9", 4430), features)
	cli := newTestNodeFull(t, cards.Visible, false, nil, nil, publicListener("8.8.4.4", 50000), features)
	srv.start(t)
	cli.start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pair := memcarrier.NewQUIC()
	q.push(carrierFrom{Carrier: pair.Server, from: client})
	_, _, err := cli.rt.Session(ctx, srv.id.DeviceID, node.DialOpt{Card: srv.peerCard(t),
		Carrier: carrierFrom{Carrier: pair.Client, from: server}})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for node.ObserverOf(cli.rt).Len() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the dialer was not told the address it is seen at")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// No profile maps ports by default. Mapping by default is for the punch socket only, and there is none
// yet: a listener the user set up in node.json stays as the user set it up.
func TestNoProfileMapsListenerPortsByDefault(t *testing.T) {
	t.Parallel()
	for _, p := range []node.Platform{node.PlatformDesktop, node.PlatformServer} {
		if node.DefaultProfile(p).PortMapping {
			t.Errorf("the %v profile maps the ports of listeners", p)
		}
	}
}

// A listener on the loopback address is reached from this machine only: the router is not asked.
func TestLoopbackListenerIsNotMapped(t *testing.T) {
	t.Parallel()
	g := &pcpRouter{}
	ln := newUDPListener(4430)
	ln.ip = "127.0.0.1"
	n := newTestNodeFull(t, cards.Visible, true, []carrier.Listener{ln}, nil, nil, func(c *node.Config) {
		c.Profile.PortMapping = true
		c.PortMap = g.config()
	})
	n.start(t)
	time.Sleep(100 * time.Millisecond)
	if g.mapped(4430, false) {
		t.Fatal("the router was asked to forward the port of a loopback listener")
	}
}
