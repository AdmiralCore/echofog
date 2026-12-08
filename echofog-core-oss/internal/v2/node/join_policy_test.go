package node_test

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// JOIN-POLICY-SPEC-1 (draft docs/protocol/v2/drafts/join-policy.md): an explicit link does not open
// noise3 across a border; the refusal is named and local; the own country of the runtime (setting,
// "do not specify") reaches D21; one observer only suggests a country; a repair of a session the
// user named keeps the T6.4 exemption.

// homeNoise3 puts B's noise3 listener at an address routeCountry maps to RU (A's local address is
// RU too unless noLocal).
func homeNoise3(c *cards.Config) { c.Listeners[0].Host = "198.51.100.30" }

// homeNoise3TLS adds B's camouflaged suites (across the border, 203.0.113.x) to the home noise3.
func homeNoise3TLS(c *cards.Config) { homeNoise3(c); bTLS(c) }

func camouflaged(c dialCall) bool { return c.suite != objects.SuiteNoise3 }

// foreignHost is where B listens for noise3 in the tests of the border: an address of another
// country. 127.0.0.1 would not do, the own network is never across the border (LOCAL-INVITE-1b).
const foreignHost = "203.0.113.5"

func foreignNoise3(c *cards.Config) { c.Listeners[0].Host = foreignHost }

func noise3To(host string) func(dialCall) bool {
	return func(c dialCall) bool { return c.suite == objects.SuiteNoise3 && c.host == host }
}

// §1.2: the journal class of the border refusal is its own: "we did not call" is not "no answer".
func TestBorderRefusalIsItsOwnClass(t *testing.T) {
	t.Parallel()
	err := fmt.Errorf("node: carrier dial: %w", carrier.ErrBorderNoCamouflage)
	if got := node.DialFailureClass(err); got != node.FailBorder {
		t.Fatalf("class %q, want %q", got, node.FailBorder)
	}
}

// §1.1, §1.2: an explicit dial (an invitation) to a card that has only noise3 across the border
// (the pilot case) sends nothing to the peer and fails with the named refusal. The link does not
// make the unmasked suite acceptable across the border.
func TestExplicitNoise3AcrossBorderIsANamedLocalRefusal(t *testing.T) {
	t.Parallel()
	w := newRouteWorld(t, routeOpts{noEntry: true, bMutate: foreignNoise3}) // B: noise3 only, in another country; no relay for A
	_, err := w.open(t, node.DialOpt{Explicit: true})
	if err == nil {
		t.Fatal("an explicit dial over noise3 across the border succeeded")
	}
	if n := w.log.count(noise3To(foreignHost)); n != 0 {
		t.Fatalf("%d noise3 dials to the peer across the border, want none", n)
	}
	if !errors.Is(err, carrier.ErrBorderNoCamouflage) {
		t.Fatalf("Open: %v, want carrier.ErrBorderNoCamouflage", err)
	}
	if got := node.DialFailureClass(err); got != node.FailBorder {
		t.Fatalf("class %q, want %q", got, node.FailBorder)
	}
}

// §2.1: the user's country setting is the initiator's own country of D21 rule 3: with no known
// public address, "RU" and an RU responder allow noise3 (the setting already decides T6.4).
func TestOwnCountrySettingReachesTheCarrierPlan(t *testing.T) {
	t.Parallel()
	w := newRouteWorld(t, routeOpts{noLocal: true, noEntry: true, bMutate: homeNoise3})
	w.a.rt.SetCountry("RU")
	_, _ = w.open(t, node.DialOpt{Explicit: true})
	if n := w.log.count(noise3To("198.51.100.30")); n == 0 {
		t.Fatal("own country RU set, responder RU: the plan left noise3 out")
	}
}

// §2.1: "do not specify" is a border for D21 too, although the local address and the responder map
// to one country.
func TestCountryNoneKeepsNoise3OutOfThePlan(t *testing.T) {
	t.Parallel()
	w := newRouteWorld(t, routeOpts{noEntry: true, bMutate: homeNoise3TLS})
	w.a.rt.SetCountry(node.CountryNone)
	_, _ = w.open(t, node.DialOpt{Explicit: true})
	if n := w.log.count(noise3To("198.51.100.30")); n != 0 {
		t.Fatalf("%d noise3 dials with no country chosen, want none", n)
	}
	if w.log.count(camouflaged) == 0 {
		t.Fatal("no camouflaged suite was tried: the plan must keep them")
	}
}

// §2.1: the setting outranks the GeoIP of the local address in D21 as it does in T6.4.
func TestCountrySettingOutranksAddrGeoIPInThePlan(t *testing.T) {
	t.Parallel()
	w := newRouteWorld(t, routeOpts{noEntry: true, bMutate: homeNoise3TLS})
	w.a.rt.SetCountry("DE")
	_, _ = w.open(t, node.DialOpt{Explicit: true})
	if n := w.log.count(noise3To("198.51.100.30")); n != 0 {
		t.Fatalf("%d noise3 dials from a DE client to an RU peer, want none", n)
	}
	if w.log.count(camouflaged) == 0 {
		t.Fatal("no camouflaged suite was tried: the plan must keep them")
	}
}

// §2.1, strict reading pending TEO Q2 (guard, green today): the platform hint alone decides the T6.4
// row but is not positive knowledge for D21, so it does not open noise3.
func TestPlatformHintAloneDoesNotOpenNoise3(t *testing.T) {
	t.Parallel()
	w := newRouteWorld(t, routeOpts{noLocal: true, noEntry: true, bMutate: homeNoise3})
	w.a.rt.SetCountryHint("RU")
	if cc, src := w.a.rt.OwnCountry(); cc != "RU" || src != node.CountryHint {
		t.Fatalf("own country %q %s, want the hint", cc, src)
	}
	_, _ = w.open(t, node.DialOpt{Explicit: true})
	if n := w.log.count(noise3To("198.51.100.30")); n != 0 {
		t.Fatalf("%d noise3 dials on a platform hint alone, want none", n)
	}
}

// §2.3: one peer's OBSERVED_ADDR gives a suggestion, never the country itself: OwnCountry stays
// unknown until the user confirms it or a second network agrees (wire.md §7.2).
func TestOneObserverSuggestsACountryButDoesNotDecideIt(t *testing.T) {
	t.Parallel()
	home := netip.MustParsePrefix("95.24.0.0/16")
	n := newTestNodeFull(t, cards.Visible, false, nil, nil, nil, func(c *node.Config) {
		c.Country = func(a netip.Addr) (string, bool) {
			if home.Contains(a) {
				return "RU", true
			}
			return "", false
		}
	})
	v := node.ObserveAddr(n.rt, session.Observation{
		Peer:     [32]byte{1},
		PeerAddr: netip.MustParseAddr("1.1.1.1"),
		Reported: netip.MustParseAddrPort("95.24.1.2:40000"),
	})
	if v != session.ObsAccepted {
		t.Fatalf("observation verdict %v, want accepted", v)
	}
	if cc, src := n.rt.OwnCountry(); cc != "" || src != node.CountryUnknown {
		t.Fatalf("one observer decided the country: %q %s", cc, src)
	}
	if cc, ok := n.rt.SuggestedCountry(); !ok || cc != "RU" {
		t.Fatalf("suggestion %q %v, want RU", cc, ok)
	}
	n.rt.SetCountry("RU") // the user confirms the suggestion
	if cc, src := n.rt.OwnCountry(); cc != "RU" || src != node.CountrySet {
		t.Fatalf("after confirming: %q %s", cc, src)
	}
}

// §1.3: a repair of a session that an explicit dial opened is explicit too (the pilot's second cause:
// the automatic redial fell under the unknown row); a session of an automatic dial stays automatic.
func TestRepairOfAnExplicitSessionStaysExplicit(t *testing.T) {
	t.Parallel()
	for _, explicit := range []bool{true, false} {
		t.Run(fmt.Sprint("explicit=", explicit), func(t *testing.T) {
			queue := newCarrierQueue()
			b := newTestNodeWith(t, cards.Visible, true, []carrier.Listener{queue}, nil, pathFeatures)
			a := newTestNodeWith(t, cards.Hidden, false, nil, nil, pathFeatures)
			b.start(t)
			a.start(t)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			pair := memcarrier.NewQUIC()
			queue.push(pair.Server)
			_, sess, err := a.rt.Session(ctx, b.id.DeviceID, node.DialOpt{Card: b.peerCard(t), Carrier: pair.Client, Explicit: explicit})
			if err != nil {
				t.Fatalf("Session: %v", err)
			}
			defer sess.Close()
			if got := node.RepairOptOf(a.rt, sess.SID()).Explicit; got != explicit {
				t.Fatalf("repair Explicit = %v, want %v", got, explicit)
			}
		})
	}
}

// §1.3: the path-migration branch of a repair adds a path with the options of the repair. An
// explicit new path is not cut by the unknown row (the UDP camouflaged suite is tried); D21 still
// applies to it.
func TestExplicitNewPathIsNotCutByTheUnknownRow(t *testing.T) {
	t.Parallel()
	w := newRouteWorld(t, routeOpts{noLocal: true, bCover: true, bMutate: func(c *cards.Config) { foreignNoise3(c); bTLS(c) }, features: true})
	// the session goes through the relay, so no direct pair is dialed (and backed off, H15) before
	if _, err := w.open(t, node.DialOpt{Explicit: true, ViaRelay: true}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if n := w.log.count(nil); n != 0 {
		t.Fatalf("%d direct dials before the new path, want none", n)
	}
	before := w.log.count(isUDPSuite)
	_, perr := w.a.rt.AddPath(w.ctx, w.b.id.DeviceID, node.DialOpt{Card: w.b.peerCard(t), Explicit: true}) // the fake suites fail
	t.Logf("AddPath: %v", perr)
	if w.log.count(isUDPSuite) == before {
		t.Fatal("an explicit new path left the UDP carriers out: the unknown row cut it")
	}
	if n := w.log.count(noise3To(foreignHost)); n != 0 {
		t.Fatalf("%d noise3 dials across the border on the new path, want none", n)
	}
}
