package node_test

import (
	"context"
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
	server := &reachClient{testNode: newTestNodeFull(t, cards.Visible, false, nil, nil, nil, nil)}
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
	if n := dials.Load(); n != 0 {
		t.Fatalf("%d direct dials", n)
	}
	if seen[0].Node == guest.id.NodeID || seen[0].Node == seen[1].Node || seen[0].Device == seen[1].Device {
		t.Fatalf("the requests are tied to the asker or to each other: %x %x", seen[0].Node[:4], seen[1].Node[:4])
	}
}
