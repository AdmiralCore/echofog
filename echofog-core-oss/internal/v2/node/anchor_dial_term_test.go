package node_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// hungDialer neither opens a carrier nor gives up before its context does.
type hungDialer struct{}

func (hungDialer) Dial(ctx context.Context, _ carrier.DialRequest) (mux.Carrier, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// A dial of an anchor of the node has a term of its own: the loop of the mailbox has none, and a dial that hangs ends with a line
// in the journal.
func TestADialOfAnOwnAnchorEndsByItsTerm(t *testing.T) {
	t.Parallel()
	journal := &lockedBuffer{}
	n := newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
		reg := carrier.NewRegistry()
		reg.RegisterDialer(objects.SuiteReality2TCP, hungDialer{})
		c.Registry = reg
		c.Log = slog.New(slog.NewTextHandler(journal, &slog.HandlerOptions{Level: slog.LevelInfo}))
	})
	n.start(t)
	node.SetAnchorDialTerm(n.rt, 300*time.Millisecond)
	anchor := thirdPartyCardOf(t, "own anchor", "203.0.113.23", 443, objects.SuiteReality2TCP)
	if err := n.rt.IngestPeerCard(anchor.Env.Raw); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- node.DialOwnAnchor(context.Background(), n.rt, anchor.DeviceID) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a session with an anchor that cannot be reached")
		}
		t.Logf("the dial ended: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("the dial of the anchor outlived its term")
	}
	if out := journal.String(); !strings.Contains(out, "anchor: reconnect") || !strings.Contains(out, "ok=false") {
		t.Fatalf("the journal does not tell of the failure: %s", out)
	}
}

// The dial of the anchor that another caller began without a term hangs: the receiver still ends by its term, and that dial ends by
// the term every dial has, so that the next try of the anchor can begin one of its own.
func TestADialBegunWithoutATermEndsToo(t *testing.T) {
	t.Parallel()
	n := newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
		reg := carrier.NewRegistry()
		reg.RegisterDialer(objects.SuiteReality2TCP, hungDialer{})
		c.Registry = reg
	})
	n.start(t)
	node.SetAnchorDialTerm(n.rt, 200*time.Millisecond)
	node.SetDialTerm(n.rt, time.Second)
	anchor := thirdPartyCardOf(t, "held anchor", "203.0.113.24", 443, objects.SuiteReality2TCP)
	if err := n.rt.IngestPeerCard(anchor.Env.Raw); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	held := make(chan error, 1)
	go func() {
		_, _, err := n.rt.Session(ctx, node.DeviceID(anchor.DeviceID), node.DialOpt{})
		held <- err
	}()
	time.Sleep(100 * time.Millisecond) // the dial without a term is under way
	own := make(chan error, 1)
	go func() { own <- node.DialOwnAnchor(context.Background(), n.rt, anchor.DeviceID) }()
	for _, w := range []struct {
		name string
		ch   chan error
	}{{"the receiver's try", own}, {"the dial without a term", held}} {
		select {
		case err := <-w.ch:
			if err == nil {
				t.Fatalf("%s: a session with an anchor that cannot be reached", w.name)
			}
			t.Logf("%s ended: %v", w.name, err)
		case <-time.After(4 * time.Second):
			t.Fatalf("%s did not end", w.name)
		}
	}
}
