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

// outageDialer reaches target over in-memory carriers, except while it is down.
type outageDialer struct {
	target *carrierQueue
	mu     sync.Mutex
	down   bool
	last   *memcarrier.Pair
}

func (d *outageDialer) Dial(context.Context, carrier.DialRequest) (mux.Carrier, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.down {
		return nil, errors.New("connection refused")
	}
	d.last = memcarrier.NewQUIC()
	d.target.push(d.last.Server)
	return d.last.Client, nil
}

func (d *outageDialer) setDown(down bool) *memcarrier.Pair {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.down = down
	return d.last
}

// An anchor of the node that was gone for ten minutes is reached again within a minute of its
// return: the pause of its carrier pair stays short, and the journal says what the tries met.
func TestAnAnchorThatComesBackIsReachedWithinAMinute(t *testing.T) {
	t.Parallel()
	raw := &fakeRaw{now: time.Now()}
	clock := func(c *node.Config) { c.CarrierClock = fakeCarrierClock{raw: raw} }
	advance := func(d time.Duration) {
		raw.mu.Lock()
		raw.now = raw.now.Add(d)
		raw.mu.Unlock()
	}

	queue := newCarrierQueue()
	anchor := newTestNodeFull(t, cards.Visible, true, []carrier.Listener{queue}, nil, func(c *cards.Config) {
		c.Listeners = []cards.Listener{{Suite: objects.SuiteReality2TCP, Host: "203.0.113.20", Port: 443,
			SNI: "example.com", Mask: c.Listeners[0].Mask}}
	}, func(c *node.Config) {
		clock(c)
		c.Profile = node.Profile{Platform: node.PlatformServer, Roles: []node.Role{node.RoleMailbox}}
	})
	dialer := &outageDialer{target: queue}
	reg := carrier.NewRegistry()
	reg.RegisterDialer(objects.SuiteReality2TCP, dialer)
	journal := &lockedBuffer{}
	client := newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
		clock(c)
		c.Registry = reg
		c.Log = slog.New(slog.NewTextHandler(journal, &slog.HandlerOptions{Level: slog.LevelInfo}))
	})
	anchor.start(t)
	client.start(t)
	if err := client.rt.IngestPeerCard(anchor.peerCard(t).Env.Raw); err != nil {
		t.Fatal(err)
	}
	reach := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return node.DialOwnAnchor(ctx, client.rt, [32]byte(anchor.id.DeviceID))
	}
	if err := reach(); err != nil {
		t.Fatalf("first dial: %v", err)
	}
	_, s, err := client.rt.Session(context.Background(), anchor.id.DeviceID, node.DialOpt{})
	if err != nil {
		t.Fatal(err)
	}
	_ = dialer.setDown(true).Server.Close()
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

	for range 20 { // ten minutes away, a try every half a minute
		advance(30 * time.Second)
		if err := reach(); err == nil {
			t.Fatal("an anchor that is away answered")
		}
	}
	dialer.setDown(false)
	for waited := time.Duration(0); ; waited += 15 * time.Second {
		if err = reach(); err == nil {
			break
		}
		if waited >= time.Minute {
			var backoff *session.PathBackoffError
			if errors.As(err, &backoff) {
				t.Fatalf("a minute after its return the pair is still closed for %v", backoff.Until.Sub(raw.Now()))
			}
			t.Fatalf("a minute after its return: %v", err)
		}
		advance(15 * time.Second)
	}

	out := journal.String()
	if !strings.Contains(out, "anchor: reconnect") || !strings.Contains(out, "reason=unreachable") || !strings.Contains(out, "ok=true") {
		t.Fatalf("the journal does not tell of the reconnect: %s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "anchor: reconnect") && (strings.Contains(line, "203.0.113.20") || strings.Contains(line, "example.com") || strings.Contains(line, anchor.id.DeviceID.String())) {
			t.Fatalf("the line carries an address or the whole device: %s", line)
		}
	}
}
