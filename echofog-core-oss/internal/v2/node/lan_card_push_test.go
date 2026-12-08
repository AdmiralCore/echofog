package node_test

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
)

func appFeatures(c *node.Config) { c.Features = node.AppFeatures() }

// holdsLANKey is whether the card p holds of the other carries the key it is dialed by on a local network.
func holdsLANKey(p, other *ordinaryPC) bool {
	card := p.rt.Cards().Peer(other.id.DeviceID)
	return card != nil && card.Body.GetLanMask() != nil
}

// The network is marked while the two already talk: each gets the other's new card on the session it has, and the
// local network is used without a reconnect. Unmarking takes the key and the name of the path away the same way.
func TestLANMarkedWhileConnectedReachesThePeerAtOnce(t *testing.T) {
	a, b := newPC(t, false, appFeatures, asBuilt), newPC(t, false, appFeatures, asBuilt)
	a.dialer.target, a.dialer.from = b.queue, netip.MustParseAddr("192.168.7.10")
	b.dialer.target, b.dialer.from = a.queue, netip.MustParseAddr("192.168.7.20")
	seg := &segment{conns: map[netip.AddrPort]*segConn{}}
	a.startLAN(t, seg, b, "192.168.7.10", 1)
	b.startLAN(t, seg, a, "192.168.7.20", 2)
	talkingOverRelay(t, a, b) // b dialed: a admitted it by a pass, b only has a session it opened itself
	if holdsLANKey(a, b) || holdsLANKey(b, a) {
		t.Fatal("a LAN key before any network was marked")
	}
	_, sidA := via(a, b)
	_, sidB := via(b, a)

	marked := time.Now()
	a.marked.Store(true)
	b.marked.Store(true)
	waitFor(t, 15*time.Second, "each holds the other's LAN key", func() bool { return holdsLANKey(a, b) && holdsLANKey(b, a) })
	onLAN := func() bool {
		va, _ := via(a, b)
		vb, _ := via(b, a)
		return va == node.ViaLAN && vb == node.ViaLAN
	}
	waitFor(t, 45*time.Second, "both send over the local network", onLAN)
	t.Logf("on the local network %v after the mark", time.Since(marked).Round(time.Second))
	sameSession(t, a, b, sidA, "marking the network")
	sameSession(t, b, a, sidB, "marking the network")

	a.marked.Store(false)
	b.marked.Store(false)
	waitFor(t, 15*time.Second, "the keys and the name of the path are gone", func() bool {
		va, _ := via(a, b)
		vb, _ := via(b, a)
		return !holdsLANKey(a, b) && !holdsLANKey(b, a) && va != node.ViaLAN && vb != node.ViaLAN
	})
	sameSession(t, a, b, sidA, "unmarking the network")
}

// A peer without card-push gets the card with the next connection; the journal says so and nothing fails.
func TestLANMarkWithAPeerThatTakesNoCardUpdates(t *testing.T) {
	var journal logBuf
	a, b := newPC(t, false, journal.into(appFeatures), asBuilt), newPC(t, false, asBuilt)
	a.startLAN(t, &segment{conns: map[netip.AddrPort]*segConn{}}, b, "192.168.7.10", 1)
	talkingOverRelay(t, a, b)
	a.marked.Store(true)
	waitFor(t, 15*time.Second, "a line about the peer that takes no card updates", func() bool {
		journal.mu.Lock()
		defer journal.mu.Unlock()
		return strings.Contains(journal.b.String(), "card-push")
	})
	if holdsLANKey(b, a) {
		t.Fatal("a card reached a peer that did not agree to card-push")
	}
	if v, _ := via(a, b); v != node.ViaRelay {
		t.Fatalf("the session is %q after the refusal", v)
	}
}
