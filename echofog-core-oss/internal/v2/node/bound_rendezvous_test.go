package node_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// A client uses a shared rendezvous secret only at a relay that offered bound-rendezvous (fail
// closed), so both ends of every session of the node must list the feature, whatever the
// configured features are.
func TestSessionsNegotiateBoundRendezvous(t *testing.T) {
	t.Parallel()
	queue := newCarrierQueue()
	b := newTestNodeWith(t, cards.Visible, true, []carrier.Listener{queue}, nil, nil)
	a := newTestNodeWith(t, cards.Hidden, false, nil, nil, nil)
	b.start(t)
	a.start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pair := memcarrier.NewQUIC()
	queue.push(pair.Server)
	_, sess, err := a.rt.Session(ctx, b.id.DeviceID, node.DialOpt{Card: b.peerCard(t), Carrier: pair.Client})
	if err != nil {
		t.Fatalf("Session: %v", err)
	}
	if !sess.HasFeature(frame.FeatureBoundRendezvous) {
		t.Fatal("the dialer did not negotiate bound-rendezvous (0x0015) with the node it dialed")
	}
}
