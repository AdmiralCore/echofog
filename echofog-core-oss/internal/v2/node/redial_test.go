package node_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/service"
)

// TestRedialCandidatesFromCardBookAndDHT: the keeper must see the peers it reached (the card book)
// and the peers the routing table learned from other sources, not only the pex table.
func TestRedialCandidatesFromCardBookAndDHT(t *testing.T) {
	t.Parallel()
	queue := newCarrierQueue()
	a := newTestNode(t, cards.Hidden, false, nil, nil)
	b := newTestNode(t, cards.Visible, true, []carrier.Listener{queue}, nil)
	mod := &fakeModule{got: make(chan node.Peer, 1), errs: make(chan error, 1)}
	registerFakeModule(t, a.rt, mod)
	registerFakeModule(t, b.rt, mod)
	b.start(t)
	a.start(t)

	pair := memcarrier.NewQUIC()
	queue.push(pair.Server)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, stream, err := a.rt.Open(ctx, b.id.DeviceID, service.Chat, node.DialOpt{
		Card:    b.peerCard(t),
		Carrier: pair.Client,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer stream.Close()

	// A card known only to the DHT routing table: it must be a dial candidate as well. Its address
	// differs from b's (the table keeps one entry per address).
	c := newTestNodeFull(t, cards.Visible, false, nil, nil, func(cfg *cards.Config) {
		cfg.Listeners[0].Port = 4431
	}, nil)
	cCard := c.peerCard(t)
	if !a.rt.RoutingTable().AddFromCard(cCard) {
		t.Fatal("the routing table refused the card")
	}

	got := map[[32]byte]bool{}
	for _, cand := range a.rt.RedialCandidates(10) {
		if cand != nil {
			got[cand.DeviceID] = true
		}
	}
	if !got[b.id.DeviceID] {
		t.Fatal("the card-book peer is not a redial candidate")
	}
	if !got[c.id.DeviceID] {
		t.Fatal("the DHT peer is not a redial candidate")
	}
	if len(got) != 2 {
		t.Fatalf("candidates = %v, want exactly the two peers", got)
	}
}
