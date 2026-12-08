package node_test

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// Two relays are known by their cards only and no direct dial to either works. The dial of the first goes through the second, whose
// own dial goes through the first: it must not wait for the dial it is part of. A caller without a term gets an error (REAL-PAIR-1:
// a node behind NAT had no session for 13 minutes after a restart).
func TestADialThroughARelayDoesNotWaitForItself(t *testing.T) {
	t.Parallel()
	n := newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
		c.DialContext = func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("no way out") }
	})
	n.start(t)
	first := thirdPartyCardOf(t, "first relay", "203.0.113.21", 443, objects.SuiteReality2TCP)
	second := thirdPartyCardOf(t, "second relay", "203.0.113.22", 443, objects.SuiteReality2TCP)
	for _, card := range []*objects.Card{first, second} {
		if err := n.rt.IngestPeerCard(card.Env.Raw); err != nil {
			t.Fatal(err)
		}
		if !n.rt.Peers().NoteSession(card, cardAddr(t, card), time.Now()) {
			t.Fatal("the card of a relay is not kept")
		}
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := n.rt.Session(context.Background(), node.DeviceID(first.DeviceID), node.DialOpt{Card: first})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a session with a relay that cannot be reached")
		}
		t.Logf("the dial ended: %v", err)
	case <-time.After(20 * time.Second):
		t.Fatal("the dial without a term did not return")
	}
}
