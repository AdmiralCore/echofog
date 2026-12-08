package node_test

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/punch"
)

var (
	gateAIP = netip.MustParseAddr("198.51.100.9")
	gateBIP = netip.MustParseAddr("203.0.113.5")
)

// datagrams reports what hole punching sent: the Init dials of A and the junk of B.
func (w *relayWorld) datagrams() (dials, junk int) {
	w.nat.mu.Lock()
	defer w.nat.mu.Unlock()
	return len(w.nat.dials), len(w.nat.junkTo)
}

// addressesSeen says which ends received the other's PEER_ADDR.
func (w *relayWorld) addressesSeen() (a, b bool) {
	_, a = w.a.rt.PeerAddrOf(w.b.id.DeviceID)
	_, b = w.b.rt.PeerAddrOf(w.a.id.DeviceID)
	return a, b
}

// The stand punches when nothing forbids it: without this, every "nothing was sent" below would
// prove nothing.
func TestDirectGatesStandPunchesWhenNothingForbids(t *testing.T) {
	t.Parallel()
	w := newRelayWorldWith(t, nil, nil)
	w.openChat(t)
	waitUntil(t, 15*time.Second, "an Init dial", func() bool { d, j := w.datagrams(); return d > 0 && j > 0 })
	if a, b := w.addressesSeen(); !a || !b {
		t.Fatalf("PEER_ADDR seen: a %v, b %v; want both", a, b)
	}
}

// Each condition of services.md §6.4 on its own, on either side, stops every punching datagram; and
// all but the peer's country stop the address exchange too, so nothing tells the other side where
// this node is.
func TestDirectGates(t *testing.T) {
	t.Parallel()
	type gate struct {
		name string
		cfg  func(c *node.Config)
		// started runs on the gated runtime before the session is made.
		started func(r *node.Runtime)
		// addresses: the condition is about the peer's country, so addresses are still asked for.
		addresses bool
	}
	gates := []gate{
		{name: "call_route relay", started: func(r *node.Runtime) { r.SetCallRoute(route.Relay) }},
		{name: "a socket opener of the application, as behind a proxy", cfg: func(c *node.Config) {
			c.DialContext = func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("proxy") }
		}},
		{name: "guard mode", cfg: func(c *node.Config) { c.Profile.Guard = true }},
		{name: "low power", cfg: func(c *node.Config) { c.Profile.LowPower = true }},
		{name: "the user switched direct paths off", cfg: func(c *node.Config) { c.Direct.Enabled = func() bool { return false } }},
		{name: "no country of its own", cfg: func(c *node.Config) { c.Profile.LocalAddrs = func() []netip.Addr { return nil } }},
		{name: "the user chose no country", started: func(r *node.Runtime) { r.SetCountry(node.CountryNone) }},
		{name: "the peer is in another country", cfg: func(c *node.Config) {
			own := c.Profile.LocalAddrs()[0]
			c.Country = func(ip netip.Addr) (string, bool) {
				if ip == own {
					return "AA", true
				}
				return "BB", true
			}
		}, addresses: true},
		{name: "the country of the peer is unknown", cfg: func(c *node.Config) {
			own := c.Profile.LocalAddrs()[0]
			c.Country = func(ip netip.Addr) (string, bool) { return "ZZ", ip == own }
		}, addresses: true},
	}
	for _, g := range gates {
		for _, side := range []string{"a", "b"} {
			t.Run(g.name+"/"+side, func(t *testing.T) {
				var mutA, mutB func(*node.Config)
				if side == "a" {
					mutA = g.cfg
				} else {
					mutB = g.cfg
				}
				w := newRelayWorldWith(t, mutA, mutB)
				if g.started != nil {
					gated := w.a
					if side == "b" {
						gated = w.b
					}
					g.started(gated.rt)
				}
				w.openChat(t)
				time.Sleep(2500 * time.Millisecond)
				if d, j := w.datagrams(); d != 0 || j != 0 {
					t.Fatalf("%d Init dials, %d junk datagrams; want none", d, j)
				}
				if a, b := w.addressesSeen(); !g.addresses && (a || b) {
					t.Fatalf("PEER_ADDR seen: a %v, b %v; want neither", a, b)
				}
			})
		}
	}
}

// The own country of a direct path: what the user set, else the hint of the platform, else GeoIP of
// a public address (wire.md §1, D21 rule 3).
func TestDirectPathsByTheOwnCountry(t *testing.T) {
	t.Parallel()
	abroad := func(c *node.Config) {
		own := c.Profile.LocalAddrs()[0]
		c.Country = func(ip netip.Addr) (string, bool) {
			if ip == own {
				return "AA", true // GeoIP of the node's own address names another country than the peer's
			}
			return "ZZ", true
		}
	}
	for _, tc := range []struct {
		name    string
		cfg     func(*node.Config)
		started func(*node.Runtime)
		punches bool
	}{
		{"GeoIP of its own address says abroad", abroad, nil, false},
		{"the user's setting outranks it", abroad, func(r *node.Runtime) { r.SetCountry("ZZ") }, true},
		{"the platform hint outranks it", abroad, func(r *node.Runtime) { r.SetCountryHint("ZZ") }, true},
		{"set by the user, no public address at all", func(c *node.Config) {
			c.Profile.LocalAddrs = func() []netip.Addr { return nil }
		}, func(r *node.Runtime) { r.SetCountry("ZZ") }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newRelayWorldWith(t, tc.cfg, tc.cfg)
			if tc.started != nil {
				tc.started(w.a.rt)
				tc.started(w.b.rt)
			}
			w.openChat(t)
			if tc.punches {
				waitUntil(t, 15*time.Second, "an Init dial", func() bool { d, _ := w.datagrams(); return d > 0 })
				return
			}
			time.Sleep(2500 * time.Millisecond)
			if d, j := w.datagrams(); d != 0 || j != 0 {
				t.Fatalf("%d Init dials, %d junk datagrams; want none", d, j)
			}
		})
	}
}

// Whether UDP may be used is decided when the peer's address is known. Before that the question has
// no destination, and the row for abroad must not answer it: in a country whose rules deny UDP
// abroad, two nodes at home got no PEER_ADDR at all.
func TestUDPIsDecidedWhenThePeerAddressIsKnown(t *testing.T) {
	t.Parallel()
	iran := func(c *node.Config) { c.Country = func(netip.Addr) (string, bool) { return "IR", true } }
	w := newRelayWorldWith(t, iran, iran)
	w.openChat(t)
	waitUntil(t, 15*time.Second, "an Init dial at home", func() bool { d, j := w.datagrams(); return d > 0 && j > 0 })
}

// A node sends to one target IP at most so often, for all its sessions together.
func TestPunchingStopsAtTheLimitOfAnAddress(t *testing.T) {
	t.Parallel()
	w := newRelayWorldWith(t, nil, nil)
	for range punch.MaxAttemptsPerTarget {
		w.a.rt.TakePunchAttempt(gateBIP)
		w.b.rt.TakePunchAttempt(gateAIP)
	}
	w.openChat(t)
	time.Sleep(2500 * time.Millisecond)
	if d, j := w.datagrams(); d != 0 || j != 0 {
		t.Fatalf("%d Init dials, %d junk datagrams to addresses that are used up", d, j)
	}
}

// ---- birthday punching: only with the owner's switch --------------------------------------------

// No profile turns birthday punching on.
func TestNoProfileHasBirthdayOn(t *testing.T) {
	t.Parallel()
	for _, p := range []node.Platform{node.PlatformDesktop, node.PlatformServer, node.PlatformAndroid, node.PlatformIOS} {
		if node.DefaultProfile(p).Birthday {
			t.Errorf("%v: the birthday flag is on by default", p)
		}
	}
}

// An application that wires a punch network does not turn birthday punching on by it: not by the
// profile flag, not by a feature in its configuration, not by a punch network that brings birthday
// sockets. The one thing that does is Config.AllowBirthday.
func TestBirthdayNeedsTheOwnersSwitch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		allow bool
	}{{"without the switch", false}, {"with it", true}} {
		t.Run(tc.name, func(t *testing.T) {
			// flag on, feature configured, a punch network with birthday sockets, symmetric NATs
			w, spy := newBirthdayRelayWorld(t, cards.Visible, false, tc.allow)
			w.openChat(t)
			if tc.allow {
				waitUntil(t, 15*time.Second, "a birthday socket opened", func() bool {
					opened, _, _, _ := spy.snapshot()
					return opened > 0
				})
			} else {
				waitUntil(t, 15*time.Second, "the ordinary punch attempt", func() bool { d, _ := w.datagrams(); return d > 0 })
				time.Sleep(500 * time.Millisecond)
				opened, sent, dialFrom, acceptOn := spy.snapshot()
				if opened != 0 || sent != 0 || dialFrom != 0 || acceptOn != 0 {
					t.Fatalf("birthday sockets opened=%d sent=%d dialFrom=%d acceptOn=%d, want none", opened, sent, dialFrom, acceptOn)
				}
				if n := spy.asked(); n != 0 {
					t.Fatalf("the punch network was asked for birthday sockets %d times", n)
				}
			}
			for name, has := range map[string]bool{
				"a": w.a.rt.SessionHasFeature(w.b.id.DeviceID, frame.FeatureBirthdayPunch),
				"b": w.b.rt.SessionHasFeature(w.a.id.DeviceID, frame.FeatureBirthdayPunch),
			} {
				if has != tc.allow {
					t.Errorf("%s: birthday-punch negotiated = %v, want %v", name, has, tc.allow)
				}
			}
		})
	}
}

// A circuit that only adds a path brings PEER_ADDR too, and both ends keep it: a session whose first
// circuit asked for no address learns the peer's from a later one.
func TestPeerAddrOfAnAddedCircuitIsKept(t *testing.T) {
	t.Parallel()
	w := newRelayWorldWith(t, nil, nil)
	for _, n := range []*testNode{w.a, w.b} {
		n.rt.SetCallRoute(route.Relay) // the first circuit: no address asked, none given
	}
	w.openChat(t)
	if a, b := w.addressesSeen(); a || b {
		t.Fatalf("PEER_ADDR seen on the first circuit: a %v, b %v", a, b)
	}
	for _, n := range []*testNode{w.a, w.b} {
		n.rt.SetCallRoute(route.Auto)
	}
	if err := w.a.rt.AddRelayPathAsking(w.ctx, w.b.id.DeviceID); err != nil {
		t.Fatalf("a second circuit: %v", err)
	}
	waitUntil(t, 5*time.Second, "both ends hold the other's PEER_ADDR", func() bool { a, b := w.addressesSeen(); return a && b })
	if pa, _ := w.a.rt.PeerAddrOf(w.b.id.DeviceID); pa.Addr() != gateBIP {
		t.Fatalf("a holds %v, want B's address", pa)
	}
	if pa, _ := w.b.rt.PeerAddrOf(w.a.id.DeviceID); pa.Addr() != gateAIP {
		t.Fatalf("b holds %v, want A's address", pa)
	}
}
