package node_test

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
)

// The application's answer to "may this peer learn my address" counts for a node with a listener as it
// does for one without: whatever the policy refuses gets neither an address asked for nor a datagram.
func TestListenerNodeAsksWhoMayLearnItsAddress(t *testing.T) {
	var asked atomic.Int64
	refuse := func(c *node.Config) {
		c.Direct.Peer = func([32]byte) bool { asked.Add(1); return false }
	}
	w := newRelayWorldWith(t, refuse, refuse)
	w.openChat(t)
	time.Sleep(3 * time.Second)
	if asked.Load() == 0 {
		t.Fatal("the policy of the application was never asked")
	}
	if dials, junk := w.datagrams(); dials != 0 || junk != 0 {
		t.Fatalf("%d Init dials, %d junk datagrams to a peer the policy refuses", dials, junk)
	}
	if a, b := w.addressesSeen(); a || b {
		t.Fatalf("PEER_ADDR was asked for and given: A %v, B %v", a, b)
	}
}

// And where the policy allows, they punch as before.
func TestListenerNodePunchesWithWhomThePolicyAllows(t *testing.T) {
	allow := func(c *node.Config) { c.Direct.Peer = func([32]byte) bool { return true } }
	w := newRelayWorldWith(t, allow, allow)
	w.openChat(t)
	waitUntil(t, 15*time.Second, "datagrams of a punch", func() bool {
		dials, junk := w.datagrams()
		return dials > 0 || junk > 0
	})
}
