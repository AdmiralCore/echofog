package node_test

import (
	"context"
	"encoding/hex"
	"log/slog"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/pkg/api/v2api"
)

// The keeper the app builds over a node that never had a session loses the first dial of its only
// entry and is in within 30 seconds of real time. Once the node has had a session, a lost entry has
// the ordinary pause again, also after every session is gone.
func TestTheKeeperOfANewNodeGetsInSoonAfterALostFirstDial(t *testing.T) {
	t.Parallel()
	server := func(queue *carrierQueue, host string) *testNode {
		n := newTestNodeFull(t, cards.Visible, true, []carrier.Listener{queue}, nil, func(c *cards.Config) {
			c.Listeners = []cards.Listener{{Suite: objects.SuiteReality2TCP, Host: host, Port: 443,
				SNI: "example.com", Mask: c.Listeners[0].Mask}}
		}, nil)
		n.start(t)
		return n
	}
	queue := newCarrierQueue()
	first, second := server(queue, "203.0.113.20"), server(newCarrierQueue(), "203.0.113.21")
	dialer := &outageDialer{target: queue}
	dialer.setDown(true)
	reg := carrier.NewRegistry()
	reg.RegisterDialer(objects.SuiteReality2TCP, dialer)
	client := newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) { c.Registry = reg })
	client.start(t)

	card := first.peerCard(t)
	addr := card.Addrs()[0]
	mask := card.MaskKeys()[addr.GetMask()-1].GetKey()
	line := "reality2-tcp://203.0.113.20:443?sni=example.com&mask=" + hex.EncodeToString(mask[1:]) +
		"&device=" + hex.EncodeToString(first.id.DeviceID[:])
	boot := bootstrap.OpenManager(bootstrap.ManagerConfig{Custom: []string{line}, SaveCustom: func([]string) error { return nil }})
	if n := len(boot.Entries()); n != 1 {
		t.Fatalf("entries: %d, %v", n, boot.Err())
	}
	entry := v2api.NewEntry(v2api.EntryConfig{Runtime: client.rt, Boot: boot})
	keeper := v2api.NewKeeper(entry.KeeperConfig(nil, nil, v2api.KeeperOptions{Probe: v2api.AlwaysUp{}}))
	keeper.Start(context.Background())
	defer keeper.Stop()
	waitFor(t, 10*time.Second, "the first dial was lost", func() bool {
		_, paused := node.PairBackoff(client.rt, "203.0.113.20", "example.com")
		return paused
	})
	dialer.setDown(false)
	waitFor(t, 30*time.Second, "the keeper got the node in", func() bool { return client.rt.LiveCount() > 0 })
	keeper.Stop()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, s, err := client.rt.Session(ctx, first.id.DeviceID, node.DialOpt{})
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	waitFor(t, 10*time.Second, "no session is left", func() bool {
		_, open := client.rt.SessionEnd(first.id.DeviceID)
		return !open
	})
	dialer.setDown(true)
	e := bootstrap.Entry{Kind: bootstrap.KindCard, Card: second.publicCard(t), Builtin: true}
	bootstrap.New(client.rt, []bootstrap.Entry{e}, nil).Log(slog.New(slog.DiscardHandler)).Run(ctx)
	until, paused := node.PairBackoff(client.rt, "203.0.113.21", "example.com")
	if wait := time.Until(until); !paused || wait < 100*time.Second {
		t.Fatalf("after the first session the lost entry is paused for %v, want the ordinary pause", wait)
	}
}
