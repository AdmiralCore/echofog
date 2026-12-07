package node_test

import (
	"context"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// Forty members of a space reach its author through the author's anchor in the same moment: the
// author answers every one of them, the ones over its handshake places after a wait.
func TestFortySendersAtOnceReachOneNodeThroughItsAnchor(t *testing.T) {
	t.Parallel()
	r := newReachRelay(t, func(c *node.Config) {
		c.Profile = node.Profile{Platform: node.PlatformServer, Roles: []node.Role{node.RoleRelay}}
	})
	member := func(i int, vis cards.Visibility) *testNode {
		n := newTestNodeFull(t, vis, false, nil, nil, func(c *cards.Config) { c.Listeners = nil }, nil)
		n.start(t)
		pair := memcarrier.NewQUIC()
		r.queue.push(carrierFrom{Carrier: pair.Server, from: netip.AddrPortFrom(netip.AddrFrom4([4]byte{203, 0, 113, byte(i + 1)}), 4000)})
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		before := len(r.rt.Status().Sessions)
		if _, _, err := n.rt.Session(ctx, r.id.DeviceID, node.DialOpt{Card: r.peerCard(t), Carrier: pair.Client}); err != nil {
			t.Fatalf("member %d joins the anchor: %v", i, err)
		}
		waitFor(t, 10*time.Second, "the anchor holds the session", func() bool { return len(r.rt.Status().Sessions) > before })
		return n
	}
	author := member(0, cards.Visible)
	card := author.peerCard(t)
	senders := make([]*testNode, 40)
	for i := range senders {
		senders[i] = member(i+1, cards.Hidden)
	}
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		reached int
		first   error
	)
	for _, n := range senders {
		wg.Add(1)
		go func(n *testNode) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_, _, err := n.rt.Session(ctx, author.id.DeviceID, node.DialOpt{Card: card, ViaRelay: true})
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				reached++
			} else if first == nil {
				first = err
			}
		}(n)
	}
	wg.Wait()
	st := r.rt.RelayStats()
	t.Logf("reached %d of 40; at the anchor: circuits %d, refused %d, target full %d", reached,
		st.Circuits.Load(), st.Refused.Load(), st.TargetFull.Load())
	if reached != 40 {
		t.Fatalf("%d of 40 reached the author: %v", reached, first)
	}
}
