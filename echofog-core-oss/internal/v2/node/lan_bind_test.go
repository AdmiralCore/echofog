package node_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// handshake.md §7 / objects.md §3.2: an hs key becomes bound to a device when a handshake completes with that
// key. The initiator of an XK handshake dials the responder's key from its card and the handshake proves the
// responder holds it, so the initiator must bind it too: the nearby-contacts feature needs the key bound on
// both sides (auto-lan.md §2), and a contact added by link is always the initiator on one side.
func TestInitiatorBindsTheResponderHsKey(t *testing.T) {
	t.Parallel()
	qb := newCarrierQueue()
	a := newTestNode(t, cards.Hidden, false, nil, nil)
	b := newTestNodeWith(t, cards.Visible, true, []carrier.Listener{qb}, nil, nil)
	a.start(t)
	b.start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p := memcarrier.NewQUIC()
	qb.push(p.Server)
	card := b.peerCard(t)
	if _, _, err := a.rt.Session(ctx, b.id.DeviceID, node.DialOpt{Card: card, Carrier: p.Client}); err != nil {
		t.Fatal(err)
	}
	if err := a.rt.IngestPeerCard(mustOwn(t, b)); err != nil {
		t.Fatal(err)
	}
	if !node.LANBound(a.rt, b.id.DeviceID) {
		t.Fatal("the initiator did not bind the hs key of the responder it completed a handshake with")
	}
}
