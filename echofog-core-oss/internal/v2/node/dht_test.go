package node_test

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// TestRoutingTableLearnsSessionPeers pins the T5.1a module registration: every authenticated
// session adds the peer's signed card to the DHT routing table (dht.md §5), and the table exists
// as soon as the runtime is started.
func TestRoutingTableLearnsSessionPeers(t *testing.T) {
	t.Parallel()
	queue := newCarrierQueue()
	a := newTestNode(t, cards.Visible, true, nil, nil)
	b := newTestNode(t, cards.Visible, true, []carrier.Listener{queue}, nil)

	b.start(t)
	a.start(t)

	if a.rt.RoutingTable() == nil || b.rt.RoutingTable() == nil {
		t.Fatal("the runtime did not open its routing table")
	}

	pair := memcarrier.NewQUIC()
	queue.push(cameFrom(pair.Server, "127.0.0.1:50123"))

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	_, sess, err := a.rt.Session(ctx, b.id.DeviceID, node.DialOpt{
		Card:    b.peerCard(t),
		Carrier: pair.Client,
	})
	if err != nil {
		t.Fatalf("Session: %v", err)
	}
	// Closed only after both sides are seen: the dialer is done with the handshake first, and a close
	// then takes the session from under the other side before it has accepted it.
	defer func() { _ = sess.Close() }()

	wait := func(name string, rt *dht.Table, want node.DeviceID) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if rt.Has(dht.DeviceID(want)) {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("%s did not add the peer to its routing table", name)
	}
	wait("initiator", a.rt.RoutingTable(), b.id.DeviceID)
	wait("responder", b.rt.RoutingTable(), a.id.DeviceID)
}

// fromCarrier is an accepted carrier that names the address the connection came from.
type fromCarrier struct {
	mux.Carrier
	from netip.AddrPort
}

func (c fromCarrier) RemoteAddr() net.Addr { return net.UDPAddrFromAddrPort(c.from) }

func cameFrom(c mux.Carrier, from string) mux.Carrier {
	return fromCarrier{Carrier: c, from: netip.MustParseAddrPort(from)}
}

// An accepted session puts its node into the table only when the card names the address the connection really
// came from: the card is the dialer's own word, and one machine can sign any number of them.
func TestInboundSessionFromAnotherAddressIsNotAdmitted(t *testing.T) {
	t.Parallel()
	queue := newCarrierQueue()
	b := newTestNode(t, cards.Visible, true, []carrier.Listener{queue}, nil)
	b.start(t)

	dial := func(from string, port uint32) *testNode {
		t.Helper()
		a := newTestNodeFull(t, cards.Visible, true, nil, nil, func(c *cards.Config) {
			for i := range c.Listeners { // one entry per address: each node its own
				c.Listeners[i].Port = port
			}
		}, nil)
		a.start(t)
		pair := memcarrier.NewQUIC()
		queue.push(cameFrom(pair.Server, from))
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, sess, err := a.rt.Session(ctx, b.id.DeviceID, node.DialOpt{Card: b.peerCard(t), Carrier: pair.Client})
		if err != nil {
			t.Fatalf("Session: %v", err)
		}
		t.Cleanup(func() { _ = sess.Close() })
		return a
	}
	liar := dial("198.18.0.9:4000", 5001)
	honest := dial("127.0.0.1:50124", 5002)

	deadline := time.Now().Add(5 * time.Second)
	for !b.rt.RoutingTable().Has(dht.DeviceID(honest.id.DeviceID)) {
		if time.Now().After(deadline) {
			t.Fatal("the node whose card names its address is not in the table")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond)
	if b.rt.RoutingTable().Has(dht.DeviceID(liar.id.DeviceID)) {
		t.Fatal("a card that does not name the source address was admitted")
	}
}
