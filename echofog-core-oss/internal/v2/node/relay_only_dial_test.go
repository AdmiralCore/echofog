package node_test

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// listedClient is a reach client whose card names an address, and which counts what it dials itself.
func listedClient(t *testing.T, dials *atomic.Int32, got func(string)) *reachClient {
	t.Helper()
	c := &reachClient{}
	c.testNode = newTestNodeFull(t, cards.Hidden, false, nil, nil, nil, func(cfg *node.Config) {
		m, err := access.New(access.Config{KV: cfg.Store.Store(access.Namespace), Cards: cfg.Cards, NoListener: true})
		if err != nil {
			t.Fatalf("access without a listener: %v", err)
		}
		c.mgr, cfg.Access, cfg.Chat = m, m, true
		cfg.DialContext = func(context.Context, string, string) (net.Conn, error) {
			dials.Add(1)
			return nil, errors.New("the test lets nothing out")
		}
		cfg.ChatEvents = chat.Events{Message: func(in chat.Incoming) error {
			got(in.Message.Text)
			return nil
		}}
	})
	t.Cleanup(c.mgr.Close)
	c.start(t)
	return c
}

// With a relay-only route a node never dials a contact itself: it goes through a relay, and with none it says so, keeps
// the letter and hands it over once there is a relay again.
func TestARelayOnlyRouteNeverDialsAContact(t *testing.T) {
	if testing.Short() {
		t.Skip("takes real seconds")
	}
	var mu sync.Mutex
	got := map[string]bool{}
	hears := func(s string) { mu.Lock(); got[s] = true; mu.Unlock() }
	has := func(s string) bool { mu.Lock(); defer mu.Unlock(); return got[s] }
	var dials, ownerDials atomic.Int32
	relay := newReachRelay(t, nil)
	owner, guest := listedClient(t, &ownerDials, hears), listedClient(t, &dials, hears)
	owner.rt.SetCallRoute(route.Relay)
	guest.rt.SetCallRoute(route.Relay)
	owner.join(t, relay)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	link, _, err := owner.rt.ReachLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, secret := openLink(t, link)
	card := owner.peerCard(t) // the full card, with its address
	if len(card.Addrs()) == 0 {
		t.Fatal("the card names no address: the test proves nothing")
	}
	dial := func() error {
		dctx, dcancel := context.WithTimeout(ctx, 15*time.Second)
		defer dcancel()
		_, _, err := guest.rt.Session(dctx, owner.id.DeviceID, node.DialOpt{Card: card, AccessSecret: secret, Explicit: true})
		return err
	}

	// no relay yet
	if err := dial(); !errors.Is(err, node.ErrRelayRequired) {
		t.Errorf("dial with no relay: %v, want relay-required", err)
	}
	if n := dials.Load(); n != 0 {
		t.Fatalf("%d direct dials with no relay", n)
	}

	pair := guest.joinPair(t, relay)
	if err := dial(); err != nil {
		t.Fatalf("dial through a relay: %v", err)
	}
	send := func(text string) {
		t.Helper()
		if _, err := guest.rt.Chat().Send(ctx, [32]byte(owner.id.NodeID), &chatpb.PersonalMessageProto{Text: text, Timestamp: time.Now().Unix()}); err != nil {
			t.Fatal(err)
		}
	}
	send("by the relay")
	waitFor(t, 10*time.Second, "the letter by the relay", func() bool { return has("by the relay") })

	// the relay is gone from the guest's side: the letter waits
	_ = pair.Client.Close()
	waitFor(t, 20*time.Second, "no session left", func() bool { return len(guest.rt.Status().Sessions) == 0 })
	send("kept")
	time.Sleep(3 * time.Second)
	if has("kept") || dials.Load() != 0 {
		t.Fatalf("with no relay: arrived=%v, direct dials=%d", has("kept"), dials.Load())
	}

	guest.join(t, relay)
	waitFor(t, 45*time.Second, "the kept letter", func() bool { return has("kept") })
	if n := dials.Load() + ownerDials.Load(); n != 0 {
		t.Fatalf("%d direct dials", n)
	}
}
