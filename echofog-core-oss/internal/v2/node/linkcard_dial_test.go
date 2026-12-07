package node_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/service"
)

// The anchor of a short link is asked through a relay only, under an identity made for that one fetch: it
// does not learn who opened the link.
func TestTheCardOfAShortLinkIsAskedForByAStranger(t *testing.T) {
	if testing.Short() {
		t.Skip("takes real seconds")
	}
	var dials atomic.Int32
	relay := newReachRelay(t, nil)
	anchor := &reachClient{testNode: newTestNodeFull(t, cards.Visible, false, nil, nil, nil, nil)}
	anchor.start(t)
	reader := closedClient(t, &dials, func(string) {})
	// counted at the attempt: a dial that is filtered or fails on the way to a relay shows too
	var direct atomic.Int32
	reader.rt.OnDirectDialForTest(func(c *objects.Card) {
		if c.DeviceID == [32]byte(anchor.id.DeviceID) {
			direct.Add(1)
		}
	})
	spec, ok := service.Builtin(service.Mailbox)
	if !ok {
		t.Fatal("no mailbox service")
	}
	asked := make(chan node.Peer, 4)
	anchor.rt.Register(spec, func(_ context.Context, p node.Peer, st *mux.Stream) {
		asked <- p
		_ = st.CloseWrite()
	})
	anchor.join(t, relay)
	card := anchor.peerCard(t)
	if len(card.Addrs()) == 0 {
		t.Fatal("the card names no address: the test proves nothing")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, err := reader.rt.LinkCardConn(ctx, card); err == nil {
		t.Fatal("asked with no relay")
	}
	reader.join(t, relay)
	var seen []node.Peer
	for range 2 {
		conn, err := reader.rt.LinkCardConn(ctx, card)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		select {
		case p := <-asked:
			seen = append(seen, p)
		case <-ctx.Done():
			t.Fatal("the anchor saw nothing")
		}
		_ = conn.Close()
	}
	time.Sleep(time.Second)
	if n := dials.Load() + direct.Load(); n != 0 {
		t.Fatalf("%d direct dials", n)
	}
	for _, p := range seen {
		if p.Path != mux.PathRelay {
			t.Fatalf("a fetch came by the path %v, not through a relay", p.Path)
		}
	}
	if seen[0].Node == reader.id.NodeID || seen[0].Node == seen[1].Node || seen[0].Device == seen[1].Device {
		t.Fatalf("the fetches are tied to the reader or to each other: %x %x", seen[0].Node[:4], seen[1].Node[:4])
	}
}
