package node_test

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/names"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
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
	// whatever arrives at that address is a direct dial: the dialer's own counter does not see them
	port, touched := sentinel(t)
	server := &reachClient{testNode: newTestNodeFull(t, cards.Visible, false, nil, nil, func(cc *cards.Config) {
		cc.Listeners[0].Port = uint32(port)
	}, nil)}
	server.start(t)
	guest := closedClient(t, &dials, func(string) {})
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
	time.Sleep(time.Second)
	if n := dials.Load() + touched.Load(); n != 0 {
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

// sentinel listens on one port by UDP and TCP and counts what comes.
func sentinel(t *testing.T) (int, *atomic.Int32) {
	t.Helper()
	n := &atomic.Int32{}
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := tcp.Addr().(*net.TCPAddr).Port
	udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tcp.Close(); _ = udp.Close() })
	go func() {
		for {
			c, err := tcp.Accept()
			if err != nil {
				return
			}
			n.Add(1)
			_ = c.Close()
		}
	}()
	go func() {
		buf := make([]byte, 2048)
		for {
			if _, _, err := udp.ReadFromUDP(buf); err != nil {
				return
			}
			n.Add(1)
		}
	}()
	return port, n
}
