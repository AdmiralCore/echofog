package node_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/service"
)

// A peer that restarted dials again while this node still keeps the dead session of before, without
// a path, for the grace of a repair. Even when the duplicate rule would keep the old one (this node
// opened it and has the smaller device ID), the new session is served: otherwise the peer is not
// heard until the grace ends.
func TestReachAPeerThatDialsAgainReplacesADeadSession(t *testing.T) {
	t.Parallel()
	type end struct {
		n *testNode
		q *carrierQueue
	}
	mk := func() end {
		q := newCarrierQueue()
		n := newTestNodeWith(t, cards.Visible, true, []carrier.Listener{q}, nil, func(c *node.Config) { c.Chat = true })
		n.start(t)
		return end{n, q}
	}
	small, big := mk(), mk()
	if bytes.Compare(small.n.id.DeviceID[:], big.n.id.DeviceID[:]) > 0 {
		small, big = big, small
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	old := memcarrier.NewQUIC()
	big.q.push(old.Server)
	_, s, err := small.n.rt.Session(ctx, big.n.id.DeviceID, node.DialOpt{Card: big.n.peerCard(t), Carrier: old.Client})
	if err != nil {
		t.Fatalf("the first session: %v", err)
	}
	_ = old.Client.Close()
	waitFor(t, 10*time.Second, "both ends lost every path", func() bool {
		if _, _, ok := s.Paths(); ok {
			return false
		}
		for _, est := range node.TableSessions(big.n.rt) {
			if _, _, ok := est.Session.Paths(); ok {
				return false
			}
		}
		return true
	})

	// the other end dials again, as after a restart
	again := memcarrier.NewQUIC()
	small.q.push(again.Server)
	_, st, err := big.n.rt.Open(ctx, small.n.id.DeviceID, service.Chat, node.DialOpt{Card: small.n.peerCard(t), Carrier: again.Client})
	if err != nil {
		t.Fatalf("a stream on the new session: %v", err)
	}
	_ = st.Close()
	waitFor(t, 10*time.Second, "the end that kept the dead session serves the new one", func() bool {
		for _, est := range node.TableSessions(small.n.rt) {
			if _, _, ok := est.Session.Paths(); ok && !est.Session.GoingAway() {
				return true
			}
		}
		return false
	})
}
