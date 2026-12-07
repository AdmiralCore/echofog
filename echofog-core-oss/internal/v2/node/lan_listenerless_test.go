package node_test

import (
	"context"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/lan"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	rp "github.com/echofog/echofog-core/internal/v2/routepolicy"
)

// ordinaryPC is a client with no listener of its own on a test segment; marked is what its user said of the network.
type ordinaryPC struct {
	*reachClient
	queue          *carrierQueue
	dialer         *lanDialer
	marked         atomic.Bool
	opened, closed atomic.Int32
}

type countedListener struct {
	carrier.Listener
	closed *atomic.Int32
}

func (l countedListener) Close() error { l.closed.Add(1); return l.Listener.Close() }

func newOrdinaryPC(t *testing.T) *ordinaryPC {
	t.Helper()
	p := &ordinaryPC{queue: newCarrierQueue(), dialer: &lanDialer{}}
	reg := carrier.NewRegistry()
	reg.RegisterDialer(objects.SuiteNoise3, p.dialer)
	p.reachClient = reachClientWith(t, func(c *node.Config) {
		c.Registry = reg
		c.Country = func(netip.Addr) (string, bool) { return "", false }
		c.NetClass = rp.NetUnknown
	})
	return p
}

func (p *ordinaryPC) startLAN(t *testing.T, seg *segment, other *ordinaryPC, ip string, slot uint16) {
	t.Helper()
	addr := netip.MustParseAddr(ip)
	l, err := p.rt.StartLAN(node.LANOptions{
		Contacts: func() []node.LANContact { return []node.LANContact{{Device: other.id.DeviceID, Active: time.Now()}} },
		Settings: func() lan.Settings { return lan.Settings{Mode: lan.ModeAuto} },
		Own:      func(string) bool { return p.marked.Load() },
		Marked:   p.marked.Load,
		Listen: func(at netip.AddrPort) (carrier.Listener, uint16, error) {
			if at.Addr() != addr {
				t.Errorf("the listener is bound to %v, not to the address on the network", at.Addr())
			}
			p.opened.Add(1)
			return countedListener{p.queue, &p.closed}, 4101, nil
		},
		Transport: &segTransport{seg: seg, slot: slot, ifc: lan.IfaceInfo{
			Iface: lan.Iface{Index: 1, Addr: addr, Prefixes: []netip.Prefix{netip.PrefixFrom(addr, 24).Masked()}},
			Name:  "lan0", Up: true, NetID: "home"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Stop)
}

func (p *ordinaryPC) lanMask(t *testing.T) bool {
	t.Helper()
	c, err := objects.VerifyCard(mustOwn(t, p.testNode), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Addrs()) != 0 {
		t.Fatalf("the card names an address: %v", c.Addrs())
	}
	return c.Body.GetLanMask() != nil
}

// pair makes two ordinary computers contacts over a relay, which then goes away.
func pairOverRelay(t *testing.T, a, b *ordinaryPC) {
	t.Helper()
	relay := newReachRelay(t, nil)
	a.join(t, relay)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	link, _, err := a.rt.ReachLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	card, secret := openLink(t, link)
	if _, _, err := b.rt.Session(ctx, a.id.DeviceID, node.DialOpt{Card: card, AccessSecret: secret, Explicit: true}); err != nil {
		t.Fatalf("meeting over the relay: %v", err)
	}
	waitFor(t, 10*time.Second, "the cards of both", func() bool {
		return node.LANBound(a.rt, b.id.DeviceID) && node.LANBound(b.rt, a.id.DeviceID)
	})
	_ = relay.rt.Stop(ctx)
	for _, n := range []*ordinaryPC{a, b} {
		for _, est := range node.TableSessions(n.rt) {
			_ = est.Session.Close()
		}
	}
	waitFor(t, 10*time.Second, "sessions closed", func() bool { return node.OpenSessions(a.rt) == 0 && node.OpenSessions(b.rt) == 0 })
}

// auto-lan.md §5.3: two ordinary computers on a network both marked find each other and connect; their cards name the
// masking key and no address.
func TestLANTwoOrdinaryComputersConnectOnAMarkedNetwork(t *testing.T) {
	a, b := newOrdinaryPC(t), newOrdinaryPC(t)
	a.dialer.target, b.dialer.target = b.queue, a.queue
	a.marked.Store(true)
	b.marked.Store(true)
	seg := &segment{conns: map[netip.AddrPort]*segConn{}}
	a.startLAN(t, seg, b, "192.168.7.10", 1)
	b.startLAN(t, seg, a, "192.168.7.20", 2)
	waitFor(t, 10*time.Second, "both cards carry the LAN key", func() bool { return a.lanMask(t) && b.lanMask(t) })
	pairOverRelay(t, a, b)
	waitFor(t, 60*time.Second, "a session over the local network", func() bool {
		return node.OpenSessions(a.rt) > 0 && node.OpenSessions(b.rt) > 0
	})
	if len(a.dialer.hosts())+len(b.dialer.hosts()) == 0 {
		t.Fatal("no dial over the segment")
	}
	// leaving the network closes the listener
	a.marked.Store(false)
	waitFor(t, 60*time.Second, "the listener closed", func() bool { return a.closed.Load() > 0 })
}

// Nothing of it on a network nobody marked, nor with a relay-only route: no key in the card, no socket, no dial.
func TestLANNoKeyAndNoListenerWithoutAMarkOrWithRelayOnly(t *testing.T) {
	a, b := newOrdinaryPC(t), newOrdinaryPC(t)
	a.dialer.target, b.dialer.target = b.queue, a.queue
	b.marked.Store(true)
	b.rt.SetCallRoute(route.Relay)
	seg := &segment{conns: map[netip.AddrPort]*segConn{}}
	a.startLAN(t, seg, b, "192.168.7.10", 1)
	b.startLAN(t, seg, a, "192.168.7.20", 2)
	time.Sleep(3 * time.Second)
	for name, p := range map[string]*ordinaryPC{"unmarked": a, "relay-only": b} {
		if p.lanMask(t) || p.opened.Load() != 0 || len(p.dialer.hosts()) != 0 {
			t.Errorf("%s: key %v, listeners %d, dials %v", name, p.lanMask(t), p.opened.Load(), p.dialer.hosts())
		}
	}
}
