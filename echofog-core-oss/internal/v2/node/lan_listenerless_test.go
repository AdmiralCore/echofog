package node_test

import (
	"context"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/noise3"
	"github.com/echofog/echofog-core/internal/v2/lan"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	rp "github.com/echofog/echofog-core/internal/v2/routepolicy"
)

// ordinaryPC is a client with no listener of its own on a test segment; marked is what its user said of the network.
type ordinaryPC struct {
	*reachClient
	queue          *carrierQueue
	dialer         *lanDialer
	real           bool // real noise3 sockets over loopback
	marked         atomic.Bool
	apart          atomic.Bool // the other is not among the contacts to look for yet: the two are not found
	opened, closed atomic.Int32
}

type countedListener struct {
	carrier.Listener
	closed *atomic.Int32
}

func (l countedListener) Close() error { l.closed.Add(1); return l.Listener.Close() }

func newOrdinaryPC(t *testing.T) *ordinaryPC { return newPC(t, false) }

func newPC(t *testing.T, real bool, more ...func(*node.Config)) *ordinaryPC {
	t.Helper()
	p := &ordinaryPC{queue: newCarrierQueue(), dialer: &lanDialer{}, real: real}
	reg := carrier.NewRegistry()
	if real {
		reg.RegisterDialer(objects.SuiteNoise3, realDialer{noise3.NewDialer(noise3.DialerConfig{})})
	} else {
		reg.RegisterDialer(objects.SuiteNoise3, p.dialer)
	}
	p.reachClient = reachClientWith(t, func(c *node.Config) {
		c.Registry = reg
		c.Country = func(netip.Addr) (string, bool) { return "", false }
		c.NetClass = rp.NetUnknown
		for _, f := range more {
			f(c)
		}
	})
	return p
}

func (p *ordinaryPC) startLAN(t *testing.T, seg *segment, other *ordinaryPC, ip string, slot uint16) {
	t.Helper()
	addr := netip.MustParseAddr(ip)
	var listen func(netip.AddrPort) (carrier.Listener, uint16, error)
	if p.real {
		// the node's own listener, bound to loopback: the segment's addresses do not exist on this computer
		listen = func(at netip.AddrPort) (carrier.Listener, uint16, error) {
			return node.LANListen(p.rt, netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), at.Port()))
		}
	}
	if !p.real {
		listen = func(at netip.AddrPort) (carrier.Listener, uint16, error) {
			if at.Addr() != addr {
				t.Errorf("the listener is bound to %v, not to the address on the network", at.Addr())
			}
			p.opened.Add(1)
			return countedListener{p.queue, &p.closed}, 4101, nil
		}
	}
	// as the app's settings: read under one lock, and the status of the node is asked while they are read. A status
	// that asked the feature anything would hang it (found by the live run, as soon as a session ran over the network)
	var settings sync.Mutex
	read := func() {
		settings.Lock()
		defer settings.Unlock()
		p.rt.Status()
	}
	l, err := p.rt.StartLAN(node.LANOptions{
		Listen: listen,
		Contacts: func() []node.LANContact {
			if p.apart.Load() {
				return nil
			}
			return []node.LANContact{{Device: other.id.DeviceID, Active: time.Now()}}
		},
		Settings: func() lan.Settings { read(); return lan.Settings{Mode: lan.ModeAuto} },
		Own:      func(string) bool { read(); return p.marked.Load() },
		Marked:   p.marked.Load,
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
func pairOverRelay(t *testing.T, a, b *ordinaryPC, whileUp ...func()) {
	t.Helper()
	relay := newReachRelay(t, nil)
	a.join(t, relay)
	b.join(t, relay)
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
	for _, f := range whileUp {
		f()
	}
	_ = relay.rt.Stop(ctx)
	for _, n := range []*ordinaryPC{a, b} {
		for _, est := range node.TableSessions(n.rt) {
			_ = est.Session.Close()
		}
	}
	waitFor(t, 10*time.Second, "sessions closed", func() bool { return node.OpenSessions(a.rt) == 0 && node.OpenSessions(b.rt) == 0 })
}

// vias is how the node names the paths of its sessions, joined.
func vias(p *ordinaryPC) (out string) {
	for _, s := range p.rt.Status().Sessions {
		out += s.Via
	}
	return out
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
	pairOverRelay(t, a, b, func() {
		for _, s := range a.rt.Status().Sessions {
			if s.Device == b.id.DeviceID && s.Via != node.ViaRelay {
				t.Errorf("the session through the relay is named %q", s.Via)
			}
		}
	})
	waitFor(t, 60*time.Second, "a session over the local network", func() bool {
		return node.OpenSessions(a.rt) > 0 && node.OpenSessions(b.rt) > 0
	})
	if len(a.dialer.hosts())+len(b.dialer.hosts()) == 0 {
		t.Fatal("no dial over the segment")
	}
	// the side that dialed: the stand-in carrier of the accepting side has a loopback address, not one of the segment
	waitFor(t, 10*time.Second, "the path is named as one over the own network", func() bool {
		return strings.Contains(vias(a)+" "+vias(b), node.ViaLAN)
	})
	// the status and the settings asked at once, many times, while the LAN session is up
	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for _, p := range []*ordinaryPC{a, b} {
			for range 4 {
				wg.Add(2)
				go func() {
					defer wg.Done()
					for range 50 {
						p.rt.Status()
					}
				}()
				go func() {
					defer wg.Done()
					for range 10 {
						p.rt.SetCallRoute(route.Auto) // pokes the feature: a tick, which reads the settings
					}
				}()
			}
		}
		wg.Wait()
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		panic("deadlock between the status of the node and the settings of the LAN feature")
	}
	// leaving the network closes the listener
	a.marked.Store(false)
	waitFor(t, 60*time.Second, "the listener closed", func() bool { return a.closed.Load() > 0 })
}

// Two people who added each other by link hold, of each other, an invitation card newer than the peer card, and only
// the peer card carries the LAN key (found by the live run: they saw each other nearby and never connected).
func TestLANConnectsWhenBothHoldANewerInvitationCard(t *testing.T) {
	a, b := newOrdinaryPC(t), newOrdinaryPC(t)
	a.dialer.target, b.dialer.target = b.queue, a.queue
	a.marked.Store(true)
	b.marked.Store(true)
	seg := &segment{conns: map[netip.AddrPort]*segConn{}}
	a.startLAN(t, seg, b, "192.168.7.10", 1)
	b.startLAN(t, seg, a, "192.168.7.20", 2)
	waitFor(t, 10*time.Second, "both cards carry the LAN key", func() bool { return a.lanMask(t) && b.lanMask(t) })
	pairOverRelay(t, a, b, func() {
		time.Sleep(1100 * time.Millisecond) // a card's seq is its second of issue
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		for _, p := range [][2]*ordinaryPC{{a, b}, {b, a}} {
			link, _, err := p[1].rt.ReachLink(ctx)
			if err != nil {
				t.Fatal(err)
			}
			card, _ := openLink(t, link)
			node.LearnCard(p[0].rt, card)
			if got := node.LatestScope(p[0].rt, p[1].id.DeviceID); got != objects.ScopeInvite {
				t.Fatalf("the newest card held is of scope %v, want the invitation", got)
			}
		}
	})
	waitFor(t, 60*time.Second, "a session over the local network", func() bool {
		return node.OpenSessions(a.rt) > 0 && node.OpenSessions(b.rt) > 0
	})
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

// The same with the real noise3 listener and dialer, over the loopback interface.
func TestLANOrdinaryComputersOverRealSockets(t *testing.T) {
	a, b := newPC(t, true), newPC(t, true)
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
}

// realDialer is the noise3 dialer with the host of the segment turned into loopback.
type realDialer struct{ d carrier.Dialer }

func (r realDialer) Dial(ctx context.Context, req carrier.DialRequest) (mux.Carrier, error) {
	req.Addr = proto.Clone(req.Addr).(*pb.Addr)
	req.Addr.Host = "127.0.0.1"
	return r.d.Dial(ctx, req)
}

// twoNets is a computer on two networks at once.
type twoNets struct{ home, other *segTransport }

func (n twoNets) Interfaces() ([]lan.IfaceInfo, error) {
	return []lan.IfaceInfo{n.home.ifc, n.other.ifc}, nil
}
func (n twoNets) Open(i lan.IfaceInfo) (lan.Conn, error) {
	if i.Index == n.home.ifc.Index {
		return n.home.Open(i)
	}
	return n.other.Open(i)
}

// With the search switched on for every network, the listener still opens on the marked one alone.
func TestLANListenerOnlyOnTheMarkedOfTwoNetworks(t *testing.T) {
	a, b := newOrdinaryPC(t), newOrdinaryPC(t)
	pairOverRelay(t, a, b)
	seg := &segment{conns: map[netip.AddrPort]*segConn{}}
	nic := func(index int, ip, id string, slot uint16) *segTransport {
		addr := netip.MustParseAddr(ip)
		return &segTransport{seg: seg, slot: slot, ifc: lan.IfaceInfo{
			Iface: lan.Iface{Index: index, Addr: addr, Prefixes: []netip.Prefix{netip.PrefixFrom(addr, 24).Masked()}},
			Name:  id, Up: true, NetID: id}}
	}
	var mu sync.Mutex
	var bound []string
	l, err := a.rt.StartLAN(node.LANOptions{
		Contacts:  func() []node.LANContact { return []node.LANContact{{Device: b.id.DeviceID, Active: time.Now()}} },
		Settings:  func() lan.Settings { return lan.Settings{Mode: lan.ModeOn} },
		Own:       func(id string) bool { return id == "home" },
		Marked:    func() bool { return true },
		Transport: twoNets{nic(1, "192.168.7.10", "home", 1), nic(2, "10.9.0.10", "cafe", 2)},
		Listen: func(at netip.AddrPort) (carrier.Listener, uint16, error) {
			mu.Lock()
			defer mu.Unlock()
			bound = append(bound, at.Addr().String())
			return newCarrierQueue(), 4101, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Stop)
	waitFor(t, 20*time.Second, "the feature is on", func() bool { return l.State().State == "on" })
	l.Poke()
	mu.Lock()
	defer mu.Unlock()
	if len(bound) != 1 || bound[0] != "192.168.7.10" {
		t.Fatalf("listeners on %v, want the marked network only", bound)
	}
}

// Behind a proxy the call route is relay whatever the user chose. The user's own "relay only" still counts there: with
// the LAN switch on, a listener runs until that setting is chosen, and not after.
func TestLANNothingWithRelayOnlyChosenBehindAProxy(t *testing.T) {
	a, other := newOrdinaryPC(t), newOrdinaryPC(t)
	pairOverRelay(t, a, other)
	node.BehindProxy(a.rt) // as with network.proxy set: the pair was made before, the dials are not the subject here
	var opened, closed atomic.Int32
	addr := netip.MustParseAddr("192.168.7.10")
	l, err := a.rt.StartLAN(node.LANOptions{
		Listen: func(netip.AddrPort) (carrier.Listener, uint16, error) {
			opened.Add(1)
			return countedListener{newCarrierQueue(), &closed}, 4101, nil
		},
		Contacts: func() []node.LANContact { return []node.LANContact{{Device: other.id.DeviceID, Active: time.Now()}} },
		Settings: func() lan.Settings { return lan.Settings{Mode: lan.ModeOn, Proxy: true} },
		Own:      func(string) bool { return true },
		Marked:   func() bool { return true },
		Transport: &segTransport{seg: &segment{conns: map[netip.AddrPort]*segConn{}}, slot: 1, ifc: lan.IfaceInfo{
			Iface: lan.Iface{Index: 1, Addr: addr, Prefixes: []netip.Prefix{netip.PrefixFrom(addr, 24).Masked()}},
			Name:  "lan0", Up: true, NetID: "home"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Stop)
	waitFor(t, 10*time.Second, "the listener with the proxy and no relay-only choice", func() bool { return opened.Load() == 1 })
	a.rt.SetCallRoute(route.Relay)
	waitFor(t, 10*time.Second, "the listener closed by the relay-only choice", func() bool { return closed.Load() > 0 })
}

// The take-over of a lost path asks the settings before it dials: a device remembered from earlier is not dialed on a
// network the user did not mark. The dial after marking shows that the remembered entry is a live one.
func TestLANTakeOverDialsOnlyOnAMarkedNetwork(t *testing.T) {
	a, b := newOrdinaryPC(t), newOrdinaryPC(t)
	rememberedSilentPeer(t, a, b)
	quietFor(t, a, "the network is not marked")
	a.marked.Store(true)
	waitFor(t, 60*time.Second, "the take-over dials on the marked network", func() bool { return len(a.dialer.hosts()) > 0 })
	// the report calls a path LAN only at an address of the marked network, not at any address of the contact
	if !node.LANOnOwnNetwork(a.rt, b.id.DeviceID, netip.MustParseAddr("192.168.7.20")) ||
		node.LANOnOwnNetwork(a.rt, b.id.DeviceID, netip.MustParseAddr("203.0.113.9")) {
		t.Fatal("LAN is not decided by the address being of the marked network")
	}
}

// Nor after "relay only" was chosen, on a marked network. The other device is also a mail server of this node, which a
// relay-only route may dial directly (onlyByRelay), and nothing was dialed before, so no carrier pair is backed off:
// only the take-over's own question stands between the remembered entry and a dial.
func TestLANTakeOverIsSilentAfterRelayOnly(t *testing.T) {
	var mailServer atomic.Pointer[[32]byte]
	a := newPC(t, false, func(c *node.Config) {
		c.MailboxVia = func() [][32]byte {
			if d := mailServer.Load(); d != nil {
				return [][32]byte{*d}
			}
			return nil
		}
	})
	b := newOrdinaryPC(t)
	a.marked.Store(true)
	rememberedSilentPeer(t, a, b, func() {
		d := [32]byte(b.id.DeviceID)
		mailServer.Store(&d)
		a.rt.SetCallRoute(route.Relay)
	})
	quietFor(t, a, "relay only")
}

// rememberedSilentPeer pairs the two, silences b's discovery, starts a's, and gives a's take-over the address b had.
func rememberedSilentPeer(t *testing.T, a, b *ordinaryPC, before ...func()) {
	t.Helper()
	a.dialer.target = b.queue
	b.marked.Store(true)
	b.startLAN(t, &segment{conns: map[netip.AddrPort]*segConn{}}, a, "192.168.7.20", 2)
	waitFor(t, 10*time.Second, "b's card carries the LAN key", func() bool { return b.lanMask(t) })
	pairOverRelay(t, a, b)
	b.rt.SetCallRoute(route.Relay) // from here on only what a remembers can make a dial
	for _, f := range before {
		f()
	}
	a.startLAN(t, &segment{conns: map[netip.AddrPort]*segConn{}}, b, "192.168.7.10", 1)
	node.LANRemember(a.rt, b.id.DeviceID, netip.MustParseAddr("192.168.7.20"))
}

func quietFor(t *testing.T, p *ordinaryPC, why string) {
	t.Helper()
	time.Sleep(9 * time.Second) // past the wait of the higher device ID and the first retry
	if d := p.dialer.hosts(); len(d) != 0 {
		t.Fatalf("%s: %d dials of the remembered address", why, len(d))
	}
}
