package node_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// pairDialer answers a direct dial with an in-memory carrier to target and keeps the pairs,
// so a test can reset the one in use.
type pairDialer struct {
	target *carrierQueue
	mu     sync.Mutex
	pairs  []*memcarrier.Pair
}

func (d *pairDialer) Dial(context.Context, carrier.DialRequest) (mux.Carrier, error) {
	p := memcarrier.NewQUIC()
	d.target.push(p.Server)
	d.mu.Lock()
	d.pairs = append(d.pairs, p)
	d.mu.Unlock()
	return p.Client, nil
}

func (d *pairDialer) last() *memcarrier.Pair {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.pairs[len(d.pairs)-1]
}

// dropAndRedial dials b directly, resets the carrier from b's side and dials again at once. A
// reuse is asked of the live session before the reset: it opens no carrier. It returns the
// refusal of the redial and the journal of a.
func dropAndRedial(t *testing.T, opt node.DialOpt, reuse ...node.DialOpt) (*testNode, *testNode, *session.PathBackoffError, *lockedBuffer) {
	t.Helper()
	qb := newCarrierQueue()
	b := newTestNodeFull(t, cards.Visible, false, []carrier.Listener{qb}, nil, func(c *cards.Config) {
		// one camouflaged address: the only suite a plan keeps while the countries are unknown
		c.Listeners = []cards.Listener{{Suite: objects.SuiteReality2TCP, Host: "203.0.113.10", Port: 443,
			SNI: "example.com", Mask: c.Listeners[0].Mask}}
	}, nil)
	dialer := &pairDialer{target: qb}
	reg := carrier.NewRegistry()
	reg.RegisterDialer(objects.SuiteReality2TCP, dialer)
	journal := &lockedBuffer{}
	a := newTestNodeWith(t, cards.Visible, false, nil, nil, func(c *node.Config) {
		c.Registry = reg
		c.Log = slog.New(slog.NewTextHandler(journal, &slog.HandlerOptions{Level: slog.LevelInfo}))
	})
	b.start(t)
	a.start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)

	opt.Card = b.peerCard(t)
	_, s, err := a.rt.Session(ctx, b.id.DeviceID, opt)
	if err != nil {
		t.Fatalf("first dial: %v", err)
	}
	for _, o := range reuse {
		o.Card = opt.Card
		if _, again, err := a.rt.Session(ctx, b.id.DeviceID, o); err != nil || again != s {
			t.Fatalf("reuse of the live session: same=%v err=%v", again == s, err)
		}
	}
	_ = dialer.last().Server.Close()
	waitFor(t, 10*time.Second, "the session has lost every path", func() bool { _, _, ok := s.Paths(); return !ok })
	_ = s.Close()
	waitFor(t, 10*time.Second, "the session ended", func() bool {
		select {
		case <-s.Done():
			return true
		default:
			return false
		}
	})

	_, _, err = a.rt.Session(ctx, b.id.DeviceID, opt)
	var backoff *session.PathBackoffError
	if !errors.As(err, &backoff) {
		t.Fatalf("redial right after the reset: %v, want the pair backed off (the test needs a reset, not silence)", err)
	}
	return a, b, backoff, journal
}

// A node the user's entry list names is backed off only briefly after its session drops, the
// journal says until when, and the redial then works (LINK-DROP-REDIAL-1).
func TestDroppedEntryNodeIsBackedOffBriefly(t *testing.T) {
	t.Parallel()
	opt := node.DialOpt{Explicit: true, EntryNode: true}
	a, b, backoff, journal := dropAndRedial(t, opt)
	if wait := time.Until(backoff.Until); wait > 3*time.Second {
		t.Fatalf("the pause after the drop is %v, want a brief one", wait)
	}
	out := journal.String()
	if !strings.Contains(out, "backed off until") {
		t.Fatalf("the journal does not say the pair is backed off: %s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "backed off until") && (strings.Contains(line, "203.0.113.10") || strings.Contains(line, "example.com") || strings.Contains(line, b.id.DeviceID.String())) {
			t.Fatalf("the pause line carries an address or a device: %s", line)
		}
	}

	opt.Card = b.peerCard(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	waitFor(t, 10*time.Second, "the redial works once the brief pause is over", func() bool {
		_, _, err := a.rt.Session(ctx, b.id.DeviceID, opt)
		return err == nil
	})
}

// The session may be older than the entry: opened by a link, then the user adds the node to the
// list, and the entry's dial gets the live session. Its pair is an entry pair all the same.
func TestEntryOnALiveSessionMarksItsPair(t *testing.T) {
	t.Parallel()
	_, _, backoff, _ := dropAndRedial(t, node.DialOpt{Explicit: true}, node.DialOpt{Explicit: true, EntryNode: true})
	if wait := time.Until(backoff.Until); wait > 3*time.Second {
		t.Fatalf("the pause after the drop is %v, want a brief one", wait)
	}
}

// Any other peer keeps the ordinary H15 backoff, a named one (a link, a call) too.
func TestDroppedOtherPeerKeepsTheOrdinaryBackoff(t *testing.T) {
	t.Parallel()
	_, _, backoff, _ := dropAndRedial(t, node.DialOpt{Explicit: true})
	if wait := time.Until(backoff.Until); wait < 100*time.Second {
		t.Fatalf("the pause is %v, want the ordinary 120 s", wait)
	}
}
