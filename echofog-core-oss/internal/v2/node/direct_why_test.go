package node_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/node"
)

type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

// refusals are the lines of the journal that say why no direct path is tried.
func (l *logBuf) refusals() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, line := range strings.Split(l.b.String(), "\n") {
		if strings.Contains(line, "node: direct path not tried") {
			out = append(out, line)
		}
	}
	return out
}

func (l *logBuf) into(mut func(*node.Config)) func(*node.Config) {
	return func(c *node.Config) {
		c.Log = slog.New(slog.NewTextHandler(l, nil))
		if mut != nil {
			mut(c)
		}
	}
}

// oneRefusal waits for the line, then checks that it says the reason, carries no address, is the only
// one of this minute and is counted in the status.
func oneRefusal(t *testing.T, l *logBuf, rt *node.Runtime, reason string) {
	t.Helper()
	waitUntil(t, 15*time.Second, "a line about the direct path", func() bool { return len(l.refusals()) > 0 })
	time.Sleep(2500 * time.Millisecond)
	lines := l.refusals()
	if len(lines) != 1 {
		t.Fatalf("%d lines in one minute for one peer: %q", len(lines), lines)
	}
	if !strings.Contains(lines[0], `reason="`+reason+`"`) || !strings.Contains(lines[0], "peer=") {
		t.Fatalf("line %q, want the reason %q and the peer", lines[0], reason)
	}
	for _, addr := range []string{"198.51.100.9", "203.0.113.5", "192.0.2.1"} {
		if strings.Contains(lines[0], addr) {
			t.Fatalf("the line carries an address: %q", lines[0])
		}
	}
	for _, s := range rt.Status().DirectSkipped {
		if s.Reason == reason && s.Peers == 1 {
			return
		}
	}
	t.Fatalf("status %+v, want one peer with %q", rt.Status().DirectSkipped, reason)
}

// Whatever keeps a node from trying a direct path is said once, in the journal and in the status
// (DIRECT-WHY-COUNTRY-1).
func TestTheReasonForNoDirectPathIsSaid(t *testing.T) {
	t.Parallel()
	abroad := func(c *node.Config) {
		own := c.Profile.LocalAddrs()[0]
		c.Country = func(ip netip.Addr) (string, bool) {
			if ip == own {
				return "AA", true
			}
			return "BB", true
		}
	}
	unknownPeer := func(c *node.Config) {
		own := c.Profile.LocalAddrs()[0]
		c.Country = func(ip netip.Addr) (string, bool) { return "ZZ", ip == own }
	}
	noCountry := func(c *node.Config) { c.Profile.LocalAddrs = func() []netip.Addr { return nil } }
	for _, tc := range []struct {
		name, side, reason string
		cfg                func(*node.Config)
		started            func(*node.Runtime)
	}{
		{"no country, caller", "a", "own country unknown", noCountry, nil},
		{"no country, called", "b", "own country unknown", noCountry, nil},
		{"call route", "a", "call route is relay", nil, func(r *node.Runtime) { r.SetCallRoute(route.Relay) }},
		{"proxy", "a", "behind a proxy", func(c *node.Config) {
			c.DialContext = func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("proxy") }
		}, nil},
		{"guard", "a", "anonymous or guard mode", func(c *node.Config) { c.Profile.Guard = true }, nil},
		{"low power", "a", "low power or suspended", func(c *node.Config) { c.Profile.LowPower = true }, nil},
		{"switched off", "a", "direct connections are switched off", func(c *node.Config) { c.Direct.Enabled = func() bool { return false } }, nil},
		{"not a contact", "a", "peer may not learn our address", func(c *node.Config) { c.Direct.Peer = func([32]byte) bool { return false } }, nil},
		{"another country, caller", "a", "peer is in another country", abroad, nil},
		{"another country, called", "b", "peer is in another country", abroad, nil},
		{"peer country unknown", "a", "peer country unknown", unknownPeer, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var l logBuf
			var w *relayWorld
			if tc.side == "a" {
				w = newRelayWorldWith(t, l.into(tc.cfg), nil)
			} else {
				w = newRelayWorldWith(t, nil, l.into(tc.cfg))
			}
			gated := w.a.rt
			if tc.side == "b" {
				gated = w.b.rt
			}
			if tc.started != nil {
				tc.started(gated)
			}
			w.openChat(t)
			oneRefusal(t, &l, gated, tc.reason)
		})
	}
}

// Nothing is said where a direct path is tried.
func TestNoReasonWhereADirectPathIsTried(t *testing.T) {
	t.Parallel()
	var l logBuf
	w := newRelayWorldWith(t, l.into(nil), nil)
	w.openChat(t)
	waitUntil(t, 15*time.Second, "an Init dial", func() bool { d, _ := w.datagrams(); return d > 0 })
	if lines := l.refusals(); len(lines) != 0 {
		t.Fatalf("%q", lines)
	}
	if s := w.a.rt.Status().DirectSkipped; len(s) != 0 {
		t.Fatalf("status %+v", s)
	}
}

// A dial by the meeting secret asks for no addresses: without one there is nothing to punch at.
func TestTheReasonOfADialByTheMeetingSecretIsSaid(t *testing.T) {
	t.Parallel()
	var l logBuf
	g := newMeetRigWith(t, l.into(func(c *node.Config) {
		pathFeatures(c)
		c.PunchNet = natNetwork{&natWorld{opened: map[[2]netip.AddrPort]bool{}, bq: newCarrierQueue()}}
		c.Country = func(netip.Addr) (string, bool) { return "ZZ", true }
		c.Direct.Peer = func([32]byte) bool { return true }
	}), pathFeatures)
	g.a.rt.SetCountry("ZZ")
	if err := g.dial(g.meet); err != nil {
		t.Fatalf("dial by the meeting secret: %v", err)
	}
	oneRefusal(t, &l, g.a.rt, "peer address unknown: dialed by the meeting secret, which asks for no addresses")
}

// A peer a direct path is tried with after all leaves the status.
func TestTheReasonLeavesTheStatusWhenAPathIsTried(t *testing.T) {
	t.Parallel()
	var l logBuf
	w := newRelayWorldWith(t, l.into(func(c *node.Config) {
		own := c.Profile.LocalAddrs()[0]
		c.Country = func(ip netip.Addr) (string, bool) {
			if ip == own {
				return "AA", true
			}
			return "BB", true
		}
	}), nil)
	w.openChat(t)
	waitUntil(t, 15*time.Second, "the reason in the status", func() bool { return len(w.a.rt.Status().DirectSkipped) == 1 })
	w.a.rt.SetCountry("BB") // the peer's country after all
	// the session of before punches again in minutes (punch.RetryMin); a new one asks at once
	_, sess, err := w.a.rt.Session(w.ctx, w.b.id.DeviceID, node.DialOpt{Card: w.b.peerCard(t), ViaRelay: true})
	if err != nil {
		t.Fatal(err)
	}
	_ = sess.Close()
	<-sess.Done()
	w.openChat(t)
	waitUntil(t, 20*time.Second, "an empty status", func() bool { return len(w.a.rt.Status().DirectSkipped) == 0 })
}

// The called end says why it gives no address, though the caller, which cannot punch either, never
// offers it anything.
func TestTheCalledEndSaysWhyItGivesNoAddress(t *testing.T) {
	t.Parallel()
	var l logBuf
	abroad := func(c *node.Config) {
		own := c.Profile.LocalAddrs()[0]
		c.Country = func(ip netip.Addr) (string, bool) {
			if ip == own {
				return "AA", true
			}
			return "BB", true
		}
	}
	w := newRelayWorldWith(t, abroad, l.into(func(c *node.Config) { c.Profile.LocalAddrs = func() []netip.Addr { return nil } }))
	w.openChat(t)
	oneRefusal(t, &l, w.b.rt, "own country unknown")
	if d, j := w.datagrams(); d != 0 || j != 0 {
		t.Fatalf("%d Init dials, %d junk datagrams: the stand does not isolate the answer to the caller", d, j)
	}
}
