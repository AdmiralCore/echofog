package node_test

import (
	"context"
	"errors"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/names"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// A name server is asked through a relay only, under an identity made for that one request
// (names.md §6): never dialed, whatever the route setting, and never by who this node is.
func TestNameServerIsAskedThroughARelayByAStranger(t *testing.T) {
	if testing.Short() {
		t.Skip("takes real seconds")
	}
	var dials atomic.Int32
	relay := newReachRelay(t, nil)
	// a server of its own, with an address in its card: there is something to dial directly
	server := &reachClient{testNode: newTestNodeFull(t, cards.Visible, false, nil, nil, nil, nil)}
	server.start(t)
	guest := closedClient(t, &dials, func(string) {})
	// counted at the attempt: a dial that is filtered or fails on the way to a relay shows too
	var direct atomic.Int32
	guest.rt.OnDirectDialForTest(func(c *objects.Card) {
		if c.DeviceID == [32]byte(server.id.DeviceID) {
			direct.Add(1)
		}
	})
	asked := make(chan node.Peer, 4)
	server.rt.Register(names.Spec(), func(_ context.Context, p node.Peer, st *mux.Stream) {
		if f, err := st.ReadFrame(); err == nil && f.Type == names.TypeHello {
			asked <- p
			_ = st.WriteFrame(names.TypePuzzle, 0, []byte{8, 1})
			_ = st.CloseWrite()
		}
	})
	server.join(t, relay)
	card := server.peerCard(t)
	if len(card.Addrs()) == 0 {
		t.Fatal("the card names no address: the test proves nothing")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, _, err := guest.rt.OpenNames(ctx, card); err == nil {
		t.Fatal("a request went out with no relay")
	}
	guest.join(t, relay)
	var seen []node.Peer
	for range 2 {
		st, done, err := guest.rt.OpenNames(ctx, card)
		if err != nil {
			t.Fatalf("OpenNames: %v", err)
		}
		if err := st.WriteFrame(names.TypeHello, 0, []byte{8, 1}); err != nil {
			t.Fatal(err)
		}
		if f, err := st.ReadFrame(); err != nil || f.Type != names.TypePuzzle {
			t.Fatalf("answer: %v %v", f.Type, err)
		}
		done()
		select {
		case p := <-asked:
			seen = append(seen, p)
		case <-ctx.Done():
			t.Fatal("the server saw nothing")
		}
	}
	// a node with a listener of its own would ask for the address exchange on any other circuit
	open := &reachClient{testNode: newTestNodeFull(t, cards.Visible, false, nil, nil, nil, func(c *node.Config) {
		c.PunchNet = punchStub{}
		c.Country = func(netip.Addr) (string, bool) { return "ZZ", true }
		c.Profile.LocalAddrs = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("203.0.113.9")} }
	})}
	open.start(t)
	var circuits, asking atomic.Int32
	open.rt.OnCircuitForTest(func(wantAddr bool) {
		circuits.Add(1)
		if wantAddr {
			asking.Add(1)
		}
	})
	open.join(t, relay)
	_, done, err := open.rt.OpenNames(ctx, card)
	if err != nil {
		t.Fatalf("OpenNames: %v", err)
	}
	done()
	if circuits.Load() == 0 || asking.Load() != 0 {
		t.Fatalf("%d circuits, %d asked for addresses", circuits.Load(), asking.Load())
	}
	time.Sleep(time.Second)
	if n := dials.Load() + direct.Load(); n != 0 {
		t.Fatalf("%d direct dials", n)
	}
	for _, p := range seen {
		if p.Path != mux.PathRelay {
			t.Fatalf("a request came by the path %v, not through a relay", p.Path)
		}
	}
	if seen[0].Node == guest.id.NodeID || seen[0].Node == seen[1].Node || seen[0].Device == seen[1].Device {
		t.Fatalf("the requests are tied to the asker or to each other: %x %x", seen[0].Node[:4], seen[1].Node[:4])
	}
}

// The name server's own node is never the relay that leads to it: it would see who asks.
func TestNameServerIsNotItsOwnRelay(t *testing.T) {
	if testing.Short() {
		t.Skip("takes real seconds")
	}
	var dials atomic.Int32
	server := newReachRelay(t, nil)
	server.rt.Register(names.Spec(), func(context.Context, node.Peer, *mux.Stream) {})
	guest := closedClient(t, &dials, func(string) {})
	guest.join(t, server)
	var circuits atomic.Int32
	guest.rt.OnCircuitForTest(func(bool) { circuits.Add(1) })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, _, err := guest.rt.OpenNames(ctx, server.peerCard(t)); err == nil {
		t.Fatal("a request went through the server itself")
	}
	if n := circuits.Load(); n != 0 {
		t.Fatalf("%d circuits were tried through the server itself", n)
	}
}

// The signed list carries no card of the name server: it is looked for by node ID and has to be of
// the device the list names.
func TestNameServerCardIsFoundByTheLine(t *testing.T) {
	if testing.Short() {
		t.Skip("takes real seconds")
	}
	var dials atomic.Int32
	relay := newReachRelay(t, nil)
	server := &reachClient{testNode: newTestNodeFull(t, cards.Visible, false, nil, nil, nil, nil)}
	server.start(t)
	server.rt.Register(names.Spec(), func(context.Context, node.Peer, *mux.Stream) {})
	server.join(t, relay)
	card := server.peerCard(t)
	guest := closedClient(t, &dials, func(string) {})
	guest.join(t, relay)
	var found []*objects.Card
	node.SetAnchorLookup(guest.rt, func(context.Context, [32]byte) ([]*objects.Card, error) { return found, nil })
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	line := names.ServerLine{Node: card.NodeID, Device: card.DeviceID, Primary: true}
	open := func(line names.ServerLine) error {
		_, done, err := guest.rt.NamesNet().Open(ctx, line)
		if err == nil {
			done()
		}
		return err
	}
	if err := open(line); !errors.Is(err, names.ErrServerUnknown) {
		t.Fatalf("no card anywhere: %v", err)
	}
	found = []*objects.Card{card}
	other := line
	other.Device = [32]byte{1}
	if err := open(other); !errors.Is(err, names.ErrServerUnknown) {
		t.Fatalf("a card of another device: %v", err)
	}
	if err := open(line); err != nil {
		t.Fatalf("the card of the line: %v", err)
	}
}
