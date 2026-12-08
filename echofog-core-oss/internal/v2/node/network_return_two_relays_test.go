package node_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
)

// A node with two relays returns, and the contact it calls back does not answer. A call is one
// CONNECT on one relay: it does not go on to the other (acceptance of NETWORK-RETURN-2: with one
// relay a call over every relay looks the same).
func TestACallBackToASilentContactIsOneConnectWithTwoRelays(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("calls and their silence take real time")
	}
	s := newRelayTrio(t, false)
	second := realRelay(t)
	secondAt := second.peerCard(t)
	keepBoth := func() {
		_ = s.keep(s.back, 3*time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _, _ = s.back.rt.Session(ctx, second.id.DeviceID, node.DialOpt{Card: secondAt})
	}
	keepBoth()
	changed := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.back.rt.NetworkChanged(ctx, node.DialOpt{})
	}
	s.network.down.Store(true)
	changed() // the node notes whom it is losing
	// the contact goes away and says nothing from here on
	stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = s.sender.rt.Stop(stop)
	time.Sleep(12 * time.Second)

	before := s.relay.rt.RelayConnectsForTest() + second.rt.RelayConnectsForTest()
	// after an outage that long the session with the contact is gone, which it is not yet after a
	// quarter of a minute: it ends as it would have
	if _, _, ok := s.back.rt.Paths(s.sender.id.DeviceID); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if _, sess, err := s.back.rt.Session(ctx, s.sender.id.DeviceID, node.DialOpt{}); err == nil {
			_ = sess.Close()
		}
		cancel()
	}
	s.network.down.Store(false)
	changed()
	// the tries of a round are over after 15 s, and who did not answer is left alone for 30 s
	for end := time.Now().Add(25 * time.Second); time.Now().Before(end); time.Sleep(time.Second) {
		keepBoth()
	}
	first, other := s.relay.rt.RelayConnectsForTest(), second.rt.RelayConnectsForTest()
	if n := first + other - before; n != 1 {
		t.Fatalf("%d CONNECT after the return (%d and %d in all), want 1", n, first, other)
	}
}
