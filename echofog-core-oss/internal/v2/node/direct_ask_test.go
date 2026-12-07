package node_test

// Two accepted contacts learn the addresses of each other on the session they already have,
// however it was opened (services.md §6.4 step 1).

import (
	"context"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/punch"
)

type askSide struct {
	*reachClient
	keeps atomic.Bool // this side keeps the other as a contact
	seen  netip.AddrPort
}

type askWorld struct {
	r    *reachRelay
	a, b *askSide // a opens the link of b
	udp  *memNet

	linkText string // the link of b that a opened
}

type askOpts struct {
	countries map[netip.Addr]string // of the two ends; nil: one country
	gap       time.Duration
	mutA      func(*node.Config)
}

// newAskWorld is two nodes without a listener that punch from sockets of their own, joined to one
// relay that sees them under two addresses.
func newAskWorld(t *testing.T, o askOpts) *askWorld {
	t.Helper()
	w := &askWorld{udp: newMemNet()}
	rq := newCarrierQueue()
	rn := newTestNodeFull(t, cards.Visible, false, []carrier.Listener{rq}, nil, relayRoleCards, func(c *node.Config) {
		c.Profile = node.Profile{Platform: node.PlatformServer, Roles: []node.Role{node.RoleRelay}}
		c.Features = node.AppFeatures()
		c.Chat = true
	})
	rn.start(t)
	w.r = &reachRelay{testNode: rn, queue: rq}
	side := func(seen netip.AddrPort, mut func(*node.Config)) *askSide {
		s := &askSide{reachClient: &reachClient{}, seen: seen}
		keeps := func([32]byte) bool { return s.keeps.Load() }
		var port atomic.Uint32
		port.Store(uint32(seen.Port()))
		s.testNode = newTestNodeFull(t, cards.Hidden, false, nil, nil,
			func(cc *cards.Config) { cc.Listeners = nil },
			func(c *node.Config) {
				m, err := access.New(access.Config{KV: c.Store.Store(access.Namespace), Cards: c.Cards, NoListener: true,
					Accepted: keeps})
				if err != nil {
					t.Fatalf("access without a listener: %v", err)
				}
				s.mgr, c.Access, c.Chat = m, m, true
				c.PunchNet = &node.PunchSocket{Listen: func() (net.PacketConn, error) {
					return w.udp.listen(netip.AddrPortFrom(seen.Addr(), uint16(port.Add(1)))), nil
				}}
				c.Features = node.AppFeatures()
				c.Direct.Peer = keeps
				c.Country = func(ip netip.Addr) (string, bool) {
					if o.countries == nil {
						return "ZZ", true
					}
					cc, ok := o.countries[ip]
					return cc, ok
				}
				c.Profile.PathMigration = true
				c.Profile.LocalAddrs = func() []netip.Addr { return []netip.Addr{seen.Addr()} }
				c.DirectAskGap = o.gap
				if mut != nil {
					mut(c)
				}
			})
		t.Cleanup(s.mgr.Close)
		s.start(t)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		pair := memcarrier.NewQUIC()
		rq.push(carrierFrom{Carrier: pair.Server, from: seen})
		before := len(rn.rt.Status().Sessions)
		if _, _, err := s.rt.Session(ctx, rn.id.DeviceID, node.DialOpt{Card: rn.peerCard(t),
			Carrier: carrierFrom{Carrier: pair.Client, from: netip.MustParseAddrPort("1.1.1.1:443")}}); err != nil {
			t.Fatalf("join the relay: %v", err)
		}
		waitFor(t, 10*time.Second, "the relay holds the session", func() bool { return len(rn.rt.Status().Sessions) > before })
		return s
	}
	w.a = side(netip.MustParseAddrPort("8.8.4.4:40000"), o.mutA)
	w.b = side(netip.MustParseAddrPort("9.9.9.9:40100"), nil)
	return w
}

// link opens the link of b from a, which keeps b from then on, and waits until each holds the pass
// of the other.
func (w *askWorld) link(t *testing.T) {
	t.Helper()
	w.a.keeps.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	link, _, err := w.b.rt.ReachLink(ctx)
	if err != nil {
		t.Fatalf("the link: %v", err)
	}
	w.linkText = link
	card, secret := openLink(t, link)
	if err := dialPass(w.a.reachClient, w.b.reachClient, card, secret, true); err != nil {
		t.Fatalf("dial by the link: %v", err)
	}
	waitFor(t, 20*time.Second, "each holds the pass of the other", func() bool {
		return w.a.rt.HasPassOfForTest(w.b.id.DeviceID) && w.b.rt.HasPassOfForTest(w.a.id.DeviceID)
	})
	w.a.rt.KickReachRegisterForTest()
	w.b.rt.KickReachRegisterForTest()
	waitFor(t, 20*time.Second, "the passes are registered", func() bool {
		return w.r.rt.RelayRegistrationsForTest(w.a.id.NodeID) > 0 && w.r.rt.RelayRegistrationsForTest(w.b.id.NodeID) > 1
	})
}

// accept is the word of b's user for a, once the node has taken it into its passes.
func (w *askWorld) accept() {
	w.b.keeps.Store(true)
	w.b.rt.KickReachRegisterForTest()
	time.Sleep(500 * time.Millisecond)
}

func (w *askWorld) addresses() bool {
	pa, okA := w.a.rt.PeerAddrOf(w.b.id.DeviceID)
	pb, okB := w.b.rt.PeerAddrOf(w.a.id.DeviceID)
	return okA && okB && pa.Addr() == w.b.seen.Addr() && pb.Addr() == w.a.seen.Addr()
}

func (w *askWorld) noAddresses(t *testing.T, d time.Duration) {
	t.Helper()
	time.Sleep(d)
	if _, ok := w.a.rt.PeerAddrOf(w.b.id.DeviceID); ok {
		t.Fatal("a was told the address of b")
	}
	if _, ok := w.b.rt.PeerAddrOf(w.a.id.DeviceID); ok {
		t.Fatal("b was told the address of a")
	}
	if w.sentAcross() {
		t.Fatal("a datagram went to the other end")
	}
}

// sentAcross says whether a punch socket has sent to the address of the other end.
func (w *askWorld) sentAcross() bool {
	w.udp.mu.Lock()
	defer w.udp.mu.Unlock()
	for addr, s := range w.udp.socks {
		other := w.a.seen.Addr()
		if addr.Addr() == other {
			other = w.b.seen.Addr()
		}
		if _, sent := s.sentTo.Load(other); sent {
			return true
		}
	}
	return false
}

func (w *askWorld) direct() bool {
	return w.a.rt.DirectUp(w.b.id.DeviceID) && w.b.rt.DirectUp(w.a.id.DeviceID)
}

func (w *askWorld) sid(t *testing.T) [16]byte {
	t.Helper()
	for _, est := range node.TableSessions(w.a.rt) {
		if est.Peer.DeviceID == [32]byte(w.b.id.DeviceID) {
			return est.SID
		}
	}
	t.Fatal("no session with b")
	return [16]byte{}
}

// T1: a contact added by a link and accepted, a new session dialed by the opener of the link with
// the pass: both ends learn the address of the other.
func TestDirectAskNewDialOfAContactAddedByLink(t *testing.T) {
	t.Parallel()
	w := newAskWorld(t, askOpts{})
	w.b.keeps.Store(true)
	w.link(t)
	// The pass b gave reaches a before the relay has its rendezvous ID, and the count link waits for
	// is met without it: a dial in between is refused "unavailable".
	pass := w.a.rt.PassSecretForTest(w.b.id.DeviceID)
	waitFor(t, 20*time.Second, "the relay holds the ID of the pass of a", func() bool {
		return w.b.rt.HoldsRendezvousForTest(punch.RendezvousID(pass, punch.Day(time.Now())))
	})
	old := w.sid(t)
	ends := []*node.Runtime{w.a.rt, w.b.rt}
	for _, rt := range ends {
		for _, est := range node.TableSessions(rt) {
			if est.SID == old {
				_ = est.Session.Close()
			}
		}
	}
	waitFor(t, 20*time.Second, "both ends dropped the session of the link", func() bool {
		for _, rt := range ends {
			for _, est := range node.TableSessions(rt) {
				if est.SID == old {
					select {
					case <-est.Session.Done():
					default:
						return false
					}
				}
			}
		}
		return true
	})
	// The relay frees the circuit after the ends have closed, and gives a pair of nodes two at most:
	// a dial in between may be refused "unavailable".
	waitFor(t, 20*time.Second, "the relay freed the circuits of the link", func() bool {
		return w.r.rt.RelayActiveCircuitsForTest() == 0
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, _, err := w.a.rt.Session(ctx, w.b.id.DeviceID, node.DialOpt{}); err != nil {
		t.Fatalf("a new session by the pass: %v", err)
	}
	waitFor(t, 15*time.Second, "both ends told the address of the other", w.addresses)
}

// The pass that arrives on the session of a link is reason enough where both keep each other.
func TestDirectAskOnTheGrantOfAPass(t *testing.T) {
	t.Parallel()
	w := newAskWorld(t, askOpts{})
	w.b.keeps.Store(true)
	w.link(t)
	waitFor(t, 30*time.Second, "a direct path", w.direct)
}

// T2, T3: the session was opened before b accepted a. Accepting, or a call from either end, gives
// the same session a direct path.
func TestDirectAskOnALiveSession(t *testing.T) {
	t.Parallel()
	for name, reason := range map[string]func(*askWorld){
		"b accepts":           func(w *askWorld) { w.b.rt.GreetContact(w.a.id.NodeID) },
		"the dialer calls":    func(w *askWorld) { w.a.rt.AskDirect(w.b.id.DeviceID) },
		"the other end calls": func(w *askWorld) { w.b.rt.AskDirect(w.a.id.DeviceID) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newAskWorld(t, askOpts{gap: 200 * time.Millisecond})
			w.link(t)
			w.noAddresses(t, 500*time.Millisecond)
			sid := w.sid(t)
			w.accept()
			reason(w)
			waitFor(t, 30*time.Second, "both ends told the address of the other", w.addresses)
			waitFor(t, 30*time.Second, "a direct path", w.direct)
			if w.sid(t) != sid {
				t.Fatal("the session was replaced")
			}
		})
	}
}

// T4: the circuit that repairs the session brings the addresses.
func TestDirectAskWithTheRepairOfACircuit(t *testing.T) {
	t.Parallel()
	w := newAskWorld(t, askOpts{})
	w.link(t)
	time.Sleep(300 * time.Millisecond)
	w.accept()
	w.noAddresses(t, 300*time.Millisecond)
	// A circuit that asked for addresses while the link was made holds the pair's second place at the
	// relay until it is retired; the new circuit of the repair needs that place.
	waitFor(t, 20*time.Second, "only the session's own circuit at the relay", func() bool {
		return w.r.rt.RelayActiveCircuitsForTest() == 1
	})
	if err := w.a.rt.RebindForTest(w.b.id.DeviceID); err != nil {
		t.Fatalf("repair: %v", err)
	}
	waitFor(t, 15*time.Second, "both ends told the address of the other", w.addresses)
}

func TestDirectAskRefusals(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		bKeeps bool
		before func(*testing.T, *askWorld)
		asks   int // circuits a opens
	}{
		"b has not accepted": {false, nil, 1},
		"a removed b":        {true, func(_ *testing.T, w *askWorld) { w.a.keeps.Store(false) }, 0},
		"calls go by relay":  {true, func(_ *testing.T, w *askWorld) { w.a.rt.SetCallRoute(route.Relay) }, 0},
		"no own country":     {true, func(_ *testing.T, w *askWorld) { w.a.rt.SetCountry(node.CountryNone) }, 0},
		"no pass, a space's way alone": {true, func(t *testing.T, w *askWorld) {
			if err := w.a.rt.ForgetReachEntryForTest(w.b.id.NodeID); err != nil {
				t.Fatal(err)
			}
		}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			// b accepts only after the session is up, so that no grant of a pass asks by itself
			w := newAskWorld(t, askOpts{gap: 200 * time.Millisecond})
			w.link(t)
			time.Sleep(500 * time.Millisecond)
			before := w.a.rt.DirectAsksForTest()
			w.b.keeps.Store(tc.bKeeps)
			if tc.before != nil {
				tc.before(t, w)
			}
			w.a.rt.AskDirect(w.b.id.DeviceID)
			w.noAddresses(t, time.Second)
			if got := w.a.rt.DirectAsksForTest() - before; got != tc.asks {
				t.Fatalf("a opened %d circuits, want %d", got, tc.asks)
			}
		})
	}
}

// A node in guard mode asks for nothing.
func TestDirectAskNotInGuardMode(t *testing.T) {
	t.Parallel()
	w := newAskWorld(t, askOpts{mutA: func(c *node.Config) { c.Profile.Guard = true }})
	w.b.keeps.Store(true)
	w.link(t)
	w.a.rt.AskDirect(w.b.id.DeviceID)
	time.Sleep(time.Second)
	if n := w.a.rt.DirectAsksForTest(); n != 0 {
		t.Fatalf("%d circuits opened", n)
	}
}

// At most one such circuit a minute to a peer.
func TestDirectAskOnceAMinute(t *testing.T) {
	t.Parallel()
	w := newAskWorld(t, askOpts{})
	w.link(t)
	time.Sleep(500 * time.Millisecond)
	for range 3 {
		w.a.rt.AskDirect(w.b.id.DeviceID)
		time.Sleep(300 * time.Millisecond)
	}
	if n := w.a.rt.DirectAsksForTest(); n != 1 {
		t.Fatalf("%d circuits in a second, want 1", n)
	}
}

// Contacts in two countries learn the addresses and send no datagram (D21).
func TestDirectAskAcrossCountries(t *testing.T) {
	t.Parallel()
	w := newAskWorld(t, askOpts{countries: map[netip.Addr]string{
		netip.MustParseAddr("8.8.4.4"): "AA", netip.MustParseAddr("9.9.9.9"): "BB"}})
	w.b.keeps.Store(true)
	w.link(t)
	waitFor(t, 15*time.Second, "both ends told the address of the other", w.addresses)
	time.Sleep(time.Second)
	if w.sentAcross() || w.direct() {
		t.Fatal("a datagram went to a contact in another country")
	}
}

// The secret of a link that stands in the reach store is held by others too: no address is asked on
// it, though this side keeps the peer.
func TestDirectAskNotBySharedSecret(t *testing.T) {
	t.Parallel()
	w := newAskWorld(t, askOpts{gap: 200 * time.Millisecond})
	w.link(t)
	time.Sleep(500 * time.Millisecond)
	if err := w.a.rt.ForgetReachEntryForTest(w.b.id.NodeID); err != nil {
		t.Fatal(err)
	}
	link, err := objects.ParseLink(w.linkText)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.a.rt.AddLinkWay(link.Card, link.Secret, w.b.id.NodeID); err != nil {
		t.Fatalf("the way of the link: %v", err)
	}
	before := w.a.rt.DirectAsksForTest()
	w.b.keeps.Store(true)
	w.a.rt.AskDirect(w.b.id.DeviceID)
	w.noAddresses(t, time.Second)
	if got := w.a.rt.DirectAsksForTest() - before; got != 0 {
		t.Fatalf("a opened %d circuits by a shared secret", got)
	}
}

// The repair of a session that was opened by a link asks for no address while the link is all this
// side has.
func TestDirectAskRepairOfALinkSession(t *testing.T) {
	t.Parallel()
	w := newAskWorld(t, askOpts{})
	w.link(t)
	wants := func() bool {
		t.Helper()
		got, err := w.a.rt.RepairWantsAddrForTest(w.b.id.DeviceID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if !wants() {
		t.Fatal("a repair by the pass of an accepted contact asks for no address")
	}
	if err := w.a.rt.ForgetReachEntryForTest(w.b.id.NodeID); err != nil {
		t.Fatal(err)
	}
	if wants() {
		t.Fatal("a repair by the secret of a link asks for the address")
	}
}
