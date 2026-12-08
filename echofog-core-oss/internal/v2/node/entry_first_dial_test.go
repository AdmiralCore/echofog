package node_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// A node that never had a session loses the first try of its only entry: the pair opens again
// within 20 seconds and the node is in within 30. After that the ordinary pauses are back.
func TestTheFirstEntryOfANewNodeIsTriedAgainSoon(t *testing.T) {
	t.Parallel()
	raw := &fakeRaw{now: time.Now()}
	clock := func(c *node.Config) { c.CarrierClock = fakeCarrierClock{raw: raw} }
	advance := func(d time.Duration) {
		raw.mu.Lock()
		raw.now = raw.now.Add(d)
		raw.mu.Unlock()
	}
	server := func(queue *carrierQueue, host string) *testNode {
		n := newTestNodeFull(t, cards.Visible, true, []carrier.Listener{queue}, nil, func(c *cards.Config) {
			c.Listeners = []cards.Listener{{Suite: objects.SuiteReality2TCP, Host: host, Port: 443,
				SNI: "example.com", Mask: c.Listeners[0].Mask}}
		}, clock)
		n.start(t)
		return n
	}
	queue, queue2 := newCarrierQueue(), newCarrierQueue()
	first, second := server(queue, "203.0.113.20"), server(queue2, "203.0.113.21")
	dialer := &outageDialer{target: queue}
	reg := carrier.NewRegistry()
	reg.RegisterDialer(objects.SuiteReality2TCP, dialer)
	journal := &lockedBuffer{}
	client := newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
		clock(c)
		c.Registry = reg
		c.Log = slog.New(slog.NewTextHandler(journal, &slog.HandlerOptions{Level: slog.LevelInfo}))
	})
	client.start(t)
	run := func(n *testNode) int {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		e := bootstrap.Entry{Kind: bootstrap.KindCard, Card: n.publicCard(t), Builtin: true}
		return bootstrap.New(client.rt, []bootstrap.Entry{e}, nil).Log(slog.New(slog.DiscardHandler)).Run(ctx).Joined
	}

	for try := range 3 { // lost three times: the pause does not grow
		dialer.setDown(true)
		if run(first) != 0 {
			t.Fatal("an entry that is away answered")
		}
		dialer.setDown(false)
		if run(first) != 0 {
			t.Fatalf("try %d: the pair was not paused at all", try)
		}
		advance(20 * time.Second)
	}
	if run(first) != 1 {
		t.Fatal("20 seconds after the third lost try the node is still out")
	}

	dialer.mu.Lock()
	dialer.target = queue2
	dialer.mu.Unlock()
	dialer.setDown(true)
	if run(second) != 0 {
		t.Fatal("an entry that is away answered")
	}
	dialer.setDown(false)
	advance(20 * time.Second)
	if run(second) != 0 {
		t.Fatal("after the first session a lost entry has the short pause still")
	}
	advance(2 * time.Minute)
	if run(second) != 1 {
		t.Fatal("after the ordinary pause the entry does not answer")
	}

	out := journal.String()
	if !strings.Contains(out, "entry: retry") || !strings.Contains(out, "reason=") {
		t.Fatalf("the journal does not tell of the retry: %s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "entry: retry") && (strings.Contains(line, "203.0.113.") || strings.Contains(line, "example.com")) {
			t.Fatalf("the line carries an address: %s", line)
		}
	}
}
