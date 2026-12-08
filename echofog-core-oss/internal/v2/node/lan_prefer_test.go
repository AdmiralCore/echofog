package node_test

import (
	"context"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/lan"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	rp "github.com/echofog/echofog-core/internal/v2/routepolicy"
)

// inbox keeps the letters a node received.
type inbox struct {
	mu  sync.Mutex
	got map[string]bool
}

func (in *inbox) config(c *node.Config) {
	c.ChatEvents = chat.Events{Message: func(m chat.Incoming) error {
		in.mu.Lock()
		defer in.mu.Unlock()
		if in.got == nil {
			in.got = map[string]bool{}
		}
		in.got[m.Message.GetText()] = true
		return nil
	}}
}

func (in *inbox) has(text string) func() bool {
	return func() bool {
		in.mu.Lock()
		defer in.mu.Unlock()
		return in.got[text]
	}
}

func letter(t *testing.T, from, to *ordinaryPC, text string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := from.rt.Chat().Send(ctx, [32]byte(to.id.NodeID), &chatpb.PersonalMessageProto{Text: text, Timestamp: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
}

// talkingOverRelay makes two ordinary computers talk through a relay that stays up.
func talkingOverRelay(t *testing.T, a, b *ordinaryPC) {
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
}

// via is how a names what it sends to b over now, and the session it is.
func via(a, b *ordinaryPC) (string, [16]byte) {
	for _, s := range a.rt.Status().Sessions {
		if s.Device == b.id.DeviceID {
			for _, est := range node.TableSessions(a.rt) {
				if est.Peer.DeviceID == [32]byte(b.id.DeviceID) {
					return s.Via, est.SID
				}
			}
		}
	}
	return "", [16]byte{}
}

func sameSession(t *testing.T, a, b *ordinaryPC, sid [16]byte, when string) {
	t.Helper()
	if _, now := via(a, b); now != sid {
		t.Fatalf("%s: the session was replaced", when)
	}
}

// movedToLAN is two contacts that talked through a relay and then moved onto one network, in the same sessions.
func movedToLAN(t *testing.T) (a, b *ordinaryPC, toA, toB *inbox, sidA, sidB [16]byte) {
	t.Helper()
	toA, toB = &inbox{}, &inbox{}
	a, b = newPC(t, false, toA.config, asBuilt), newPC(t, false, toB.config, asBuilt) // path-migration, as the app
	a.dialer.target, a.dialer.from = b.queue, netip.MustParseAddr("192.168.7.10")
	b.dialer.target, b.dialer.from = a.queue, netip.MustParseAddr("192.168.7.20")
	a.marked.Store(true)
	b.marked.Store(true)
	// the search runs from the start, as in the app: the cards of the two carry the LAN key when they meet
	a.apart.Store(true)
	b.apart.Store(true)
	seg := &segment{conns: map[netip.AddrPort]*segConn{}}
	a.startLAN(t, seg, b, "192.168.7.10", 1)
	b.startLAN(t, seg, a, "192.168.7.20", 2)
	waitFor(t, 10*time.Second, "both cards carry the LAN key", func() bool { return a.lanMask(t) && b.lanMask(t) })
	talkingOverRelay(t, a, b)
	letter(t, a, b, "relay")
	waitFor(t, 20*time.Second, "the letter through the relay", toB.has("relay"))
	_, sidA = via(a, b)
	_, sidB = via(b, a)

	if len(a.dialer.hosts())+len(b.dialer.hosts()) != 0 {
		t.Fatal("dialed before the two were found")
	}
	a.apart.Store(false) // found now
	b.apart.Store(false)
	onLAN := func() bool {
		va, _ := via(a, b)
		vb, _ := via(b, a)
		return va == node.ViaLAN && vb == node.ViaLAN
	}
	// discovery takes the first beacons; the move itself is a matter of seconds
	waitFor(t, 45*time.Second, "both send over the local network", onLAN)
	sameSession(t, a, b, sidA, "moving to the network")
	sameSession(t, b, a, sidB, "moving to the network")
	return a, b, toA, toB, sidA, sidB
}

// Choosing "relay only" closes the local path of a live session at once; it goes on through the relay.
func TestLANPathIsClosedByRelayOnly(t *testing.T) {
	a, b, _, toB, sidA, sidB := movedToLAN(t)
	a.rt.SetCallRoute(route.Relay)
	waitFor(t, 3*time.Second, "both are back on the relay", func() bool {
		va, _ := via(a, b)
		vb, _ := via(b, a)
		return va == node.ViaRelay && vb == node.ViaRelay
	})
	sameSession(t, a, b, sidA, "choosing relay only")
	sameSession(t, b, a, sidB, "choosing relay only")
	letter(t, a, b, "relay only now")
	waitFor(t, 20*time.Second, "the letter after the choice", toB.has("relay only now"))
}

// Two contacts talk through a relay with the internet alive, then are found on one network: the same session gets a path
// over it and both send on that path; when the network goes, they are back on the relay with the session unbroken.
func TestLANPathJoinsASessionThroughARelayAndLeavesIt(t *testing.T) {
	a, b, toA, toB, sidA, sidB := movedToLAN(t)
	letter(t, a, b, "over the network")
	letter(t, b, a, "and back")
	waitFor(t, 10*time.Second, "the letter over the network", toB.has("over the network"))
	waitFor(t, 10*time.Second, "the answer", toA.has("and back"))
	// it stays one path, not one a second
	time.Sleep(3 * time.Second)
	if n := len(a.dialer.hosts()) + len(b.dialer.hosts()); n > 2 {
		t.Errorf("%d dials over the network for one path", n)
	}

	a.dialer.cut()
	b.dialer.cut()
	waitFor(t, 15*time.Second, "both are back on the relay", func() bool {
		va, _ := via(a, b)
		vb, _ := via(b, a)
		return va == node.ViaRelay && vb == node.ViaRelay
	})
	sameSession(t, a, b, sidA, "leaving the network")
	sameSession(t, b, a, sidB, "leaving the network")
	letter(t, a, b, "through the relay again")
	waitFor(t, 20*time.Second, "the letter after the network went", toB.has("through the relay again"))
}

// With "relay only" chosen, a contact remembered on the network gets no path over it.
func TestLANAddsNoPathToASessionWithRelayOnly(t *testing.T) {
	a, b := newPC(t, false, asBuilt), newPC(t, false, asBuilt)
	a.dialer.target, a.dialer.from = b.queue, netip.MustParseAddr("192.168.7.10")
	a.marked.Store(true)
	b.marked.Store(true)
	b.startLAN(t, &segment{conns: map[netip.AddrPort]*segConn{}}, a, "192.168.7.20", 2)
	waitFor(t, 10*time.Second, "b's card carries the LAN key", func() bool { return b.lanMask(t) })
	talkingOverRelay(t, a, b)
	b.rt.SetCallRoute(route.Relay) // from here on only what a remembers can make a dial
	a.rt.SetCallRoute(route.Relay)
	a.startLAN(t, &segment{conns: map[netip.AddrPort]*segConn{}}, b, "192.168.7.10", 1)
	node.LANRemember(a.rt, b.id.DeviceID, netip.MustParseAddr("192.168.7.20"))
	quietFor(t, a, "relay only")
	if v, _ := via(a, b); v != node.ViaRelay {
		t.Fatalf("the path in use is %q", v)
	}
}

// A session that runs directly through the internet moves too: the other direct path being as good a one by the rules
// of the session says nothing of its being the own network.
func TestLANPathJoinsADirectSessionThroughTheInternet(t *testing.T) {
	t.Parallel()
	qa, qb := newCarrierQueue(), newCarrierQueue()
	var bound atomic.Int32
	mk := func(q *carrierQueue, d *lanDialer, port uint32) *testNode {
		reg := carrier.NewRegistry()
		reg.RegisterDialer(objects.SuiteNoise3, localOnly{d})
		return newTestNodeFull(t, cards.Visible, true, []carrier.Listener{q}, nil,
			func(c *cards.Config) { c.Listeners[0].Port = port },
			func(c *node.Config) {
				c.Registry = reg
				c.Country = func(netip.Addr) (string, bool) { return "", false }
				c.NetClass = rp.NetUnknown
				c.Profile = node.DefaultProfile(node.PlatformDesktop)
				c.Profile.BindLAN = func(uintptr) error { bound.Add(1); return nil }
			})
	}
	da := &lanDialer{target: qb, from: netip.MustParseAddr("192.168.7.10")}
	db := &lanDialer{target: qa, from: netip.MustParseAddr("192.168.7.20")}
	// auto-lan.md §8.2: the socket of a dial to a neighbour goes through BindLAN, the one of an added path too
	var unbound atomic.Int32
	seen := func(req carrier.DialRequest) {
		before := bound.Load()
		if req.DialContext != nil {
			if c, err := req.DialContext(context.Background(), "udp", "127.0.0.1:9"); err == nil {
				_ = c.Close()
			}
		}
		if bound.Load() == before {
			unbound.Add(1)
		}
	}
	da.seen, db.seen = seen, seen
	a, b := mk(qa, da, 4101), mk(qb, db, 4102)
	a.start(t)
	b.start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	internet := memcarrier.NewQUIC()
	internet.SetDelay(0) // no worse than the network by any measure of the session
	qb.push(carrierFrom{internet.Server, netip.MustParseAddrPort("203.0.113.1:4101")})
	if _, _, err := a.rt.Session(ctx, b.id.DeviceID, node.DialOpt{Card: b.peerCard(t),
		Carrier: carrierFrom{internet.Client, netip.MustParseAddrPort("203.0.113.2:4102")}}); err != nil {
		t.Fatalf("the session: %v", err)
	}
	waitFor(t, 10*time.Second, "both sides", func() bool { return node.OpenSessions(b.rt) > 0 })
	for _, pr := range []struct{ rt, of *testNode }{{a, b}, {b, a}} {
		if err := pr.rt.rt.IngestPeerCard(mustOwn(t, pr.of)); err != nil {
			t.Fatal(err)
		}
	}
	seg := &segment{conns: map[netip.AddrPort]*segConn{}}
	start := func(n, other *testNode, ip string, slot uint16) {
		addr := netip.MustParseAddr(ip)
		l, err := n.rt.StartLAN(node.LANOptions{
			Contacts: func() []node.LANContact { return []node.LANContact{{Device: other.id.DeviceID, Active: time.Now()}} },
			Settings: func() lan.Settings { return lan.Settings{Mode: lan.ModeAuto} },
			Own:      func(string) bool { return true },
			Transport: &segTransport{seg: seg, slot: slot, ifc: lan.IfaceInfo{
				Iface: lan.Iface{Index: 1, Addr: addr, Prefixes: []netip.Prefix{netip.PrefixFrom(addr, 24).Masked()}},
				Name:  "lan0", Up: true, NetID: "home"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(l.Stop)
	}
	start(a, b, "192.168.7.10", 1)
	start(b, a, "192.168.7.20", 2)
	onLAN := func(n, other *testNode) bool {
		for _, s := range n.rt.Status().Sessions {
			if s.Device == other.id.DeviceID {
				return s.Via == node.ViaLAN
			}
		}
		return false
	}
	waitFor(t, 30*time.Second, "both send over the local network", func() bool { return onLAN(a, b) && onLAN(b, a) })
	time.Sleep(3 * time.Second)
	if !onLAN(a, b) || !onLAN(b, a) {
		t.Fatal("it did not stay on the network")
	}
	// the path it has is used, not another one dialed every few seconds
	if n := len(da.hosts()) + len(db.hosts()); n > 2 {
		t.Errorf("%d dials over the network for one path", n)
	}
	if n := unbound.Load(); n > 0 {
		t.Errorf("%d dials over the network went through a socket BindLAN did not see", n)
	}
}

// The side that only answered a probe has no address to dial yet (auto-lan.md §5.2), but the other is on its network: a
// path to it there is one over the local network, to be named so and sent on. Found by the live run: one of the two
// moved and the other did not.
func TestLANKnowsAContactItOnlyHeardAProbeOf(t *testing.T) {
	a, b := newOrdinaryPC(t), newOrdinaryPC(t)
	a.dialer.target = b.queue
	a.marked.Store(true)
	pairOverRelay(t, a, b)
	a.startLAN(t, &segment{conns: map[netip.AddrPort]*segConn{}}, b, "192.168.7.10", 1)
	at := netip.MustParseAddr("192.168.7.20")
	node.LANHeard(a.rt, b.id.DeviceID, at)
	waitFor(t, 10*time.Second, "the contact counts as on the own network", func() bool {
		return node.LANOnOwnNetwork(a.rt, b.id.DeviceID, at)
	})
	quietFor(t, a, "nothing but a probe was heard")
}

// A node that saves power looks for nobody: no socket, no LAN key in its card (auto-lan.md §8).
func TestLANOpensNothingOnANodeThatSavesPower(t *testing.T) {
	a, b := newPC(t, false, asBuilt, func(c *node.Config) { c.Profile.LowPower = true }), newPC(t, false, asBuilt)
	a.marked.Store(true)
	b.marked.Store(true)
	talkingOverRelay(t, a, b)
	seg := &segment{conns: map[netip.AddrPort]*segConn{}}
	a.startLAN(t, seg, b, "192.168.7.10", 1)
	time.Sleep(2 * time.Second)
	seg.mu.Lock()
	defer seg.mu.Unlock()
	if len(seg.conns) != 0 || a.lanMask(t) {
		t.Fatalf("%d sockets, LAN key %v", len(seg.conns), a.lanMask(t))
	}
}
