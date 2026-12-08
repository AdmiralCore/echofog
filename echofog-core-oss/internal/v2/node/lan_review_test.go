package node_test

import (
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
)

// A device that is not in the contacts any more (blocked, removed) is not dialed, though it answered on this
// network a moment ago and the node holds its card.
func TestLANDoesNotDialWhoIsNoContactAnyMore(t *testing.T) {
	t.Parallel()
	p := newLANPair(t)
	waitFor(t, 20*time.Second, "the feature runs", func() bool { return p.la.State().State == "on" })
	gone := p.node(newCarrierQueue(), &lanDialer{target: newCarrierQueue()}, 4103)
	gone.start(t)
	if err := p.a.rt.IngestPeerCard(mustOwn(t, gone)); err != nil {
		t.Fatal(err)
	}
	// what the watcher is left with after the removal: the answer it had from the device
	node.LANRemember(p.a.rt, gone.id.DeviceID, netip.MustParseAddr("192.168.7.99"))
	time.Sleep(8 * time.Second) // past the wait of the higher ID
	if slices.Contains(p.da.hosts(), "192.168.7.99") {
		t.Fatalf("dialed a device that is no contact: %v", p.da.hosts())
	}
}
