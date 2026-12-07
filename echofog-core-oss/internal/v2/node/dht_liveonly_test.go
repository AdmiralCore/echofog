package node_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// The liveness check of the routing table is background traffic too: on a phone (Profile.DHTLiveOnly)
// it asks over a session that is there and dials nobody, as the lookup does. Without a session the
// answer is "unavailable", which says nothing about the peer.
func TestTheLivenessCheckOfAPhoneDialsNobody(t *testing.T) {
	t.Parallel()
	queue := newCarrierQueue()
	phone := newTestNodeWith(t, cards.Visible, true, nil, nil, func(c *node.Config) {
		c.Profile = node.DefaultProfile(node.PlatformAndroid)
	})
	peer := newTestNode(t, cards.Visible, true, []carrier.Listener{queue}, nil)
	peer.start(t)
	phone.start(t)
	card := peer.peerCard(t)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	err := phone.rt.DHTPingForTest(ctx, card)
	if !errors.Is(err, dht.ErrUnavailable) {
		t.Fatalf("a ping without a session = %v, want dht.ErrUnavailable (nobody is dialed)", err)
	}
	if _, live := phone.rt.SessionEnd(peer.id.DeviceID); live {
		t.Fatal("the liveness check opened a session on a phone")
	}

	// With a session the check goes over it.
	pair := memcarrier.NewQUIC()
	queue.push(pair.Server)
	_, sess, err := phone.rt.Session(ctx, peer.id.DeviceID, node.DialOpt{Card: card, Carrier: pair.Client})
	if err != nil {
		t.Fatalf("Session: %v", err)
	}
	defer sess.Close()
	if err := phone.rt.DHTPingForTest(ctx, card); err != nil {
		t.Fatalf("a ping over a live session: %v", err)
	}
}
