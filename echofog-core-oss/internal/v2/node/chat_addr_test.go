package node_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/clock"
	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/service"
)

// ownCard is the node's own card envelope of a scope.
func ownCard(t *testing.T, n *testNode, s objects.Scope) []byte {
	t.Helper()
	env, ok := n.rt.Cards().Own(s)
	if !ok {
		t.Fatal("no card")
	}
	return env
}

// R1: two nodes with exchanged cards and a session, no DHT answer anywhere: the message arrives.
func TestChatReachesAContactWithoutTheDHT(t *testing.T) {
	t.Parallel()
	queue := newCarrierQueue()
	var mu sync.Mutex
	var got []string
	a := chatNode(t, cards.Hidden, nil)
	b := newTestNodeWith(t, cards.Visible, true, []carrier.Listener{queue}, nil, func(c *node.Config) {
		c.Chat = true
		c.ChatEvents = chat.Events{Message: func(in chat.Incoming) error {
			mu.Lock()
			got = append(got, in.Message.Text)
			mu.Unlock()
			return nil
		}}
	})
	b.start(t)
	a.start(t)
	st, err := openChat(t, a, b, queue) // the live session
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	if err := a.rt.IngestPeerCard(ownCard(t, b, objects.ScopePeer)); err != nil {
		t.Fatal(err)
	}
	if err := b.rt.IngestPeerCard(ownCard(t, a, objects.ScopePeer)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	if _, err := a.rt.Chat().Send(ctx, [32]byte(b.id.NodeID), &chatpb.PersonalMessageProto{Text: "hi", Timestamp: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	for ctx.Err() == nil {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n > 0 {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("the message did not arrive without the DHT")
}

// R14: files/2 finds the devices of a known contact without the DHT.
func TestFilesOpenForAKnownContactWithoutTheDHT(t *testing.T) {
	t.Parallel()
	queue := newCarrierQueue()
	a := newTestNodeWith(t, cards.Hidden, true, nil, nil, func(c *node.Config) { c.Chat, c.Files = true, true })
	b := newTestNodeWith(t, cards.Visible, true, []carrier.Listener{queue}, nil, func(c *node.Config) { c.Chat, c.Files = true, true })
	b.start(t)
	a.start(t)
	st, err := openChat(t, a, b, queue)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	if err := a.rt.IngestPeerCard(ownCard(t, b, objects.ScopePeer)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	fs, err := a.rt.OpenFiles(ctx, [32]byte(b.id.NodeID))
	if err != nil {
		t.Fatalf("OpenFiles without the DHT: %v", err)
	}
	_ = fs.Close()
}

// R2: an expired card is not dialled, not a redial candidate, not a LAN contact; before the expiry it is.
func TestExpiredCardIsNotUsedByTheNode(t *testing.T) {
	t.Parallel()
	raw := &fakeRaw{now: time.Now()}
	clk, err := clock.New(clock.Config{Now: raw.Now})
	if err != nil {
		t.Fatal(err)
	}
	a := newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
		c.Clock, c.CarrierClock = clk, fakeCarrierClock{raw}
	})
	b := newTestNode(t, cards.Visible, true, nil, nil)
	a.start(t)
	if err := a.rt.IngestPeerCard(ownCard(t, b, objects.ScopePeer)); err != nil {
		t.Fatal(err)
	}
	open := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _, err := a.rt.Open(ctx, b.id.DeviceID, service.Chat, node.DialOpt{})
		return err
	}
	if err := open(); errors.Is(err, node.ErrNoPeerCard) {
		t.Fatalf("a live card was not found: %v", err)
	}
	if len(a.rt.RedialCandidates(10)) != 1 {
		t.Fatal("the live card is not a redial candidate")
	}
	raw.mu.Lock()
	raw.now = raw.now.Add(8 * 24 * time.Hour)
	raw.mu.Unlock()
	if err := open(); !errors.Is(err, node.ErrNoPeerCard) {
		t.Fatalf("an expired card was dialled: %v", err)
	}
	if n := len(a.rt.RedialCandidates(10)); n != 0 {
		t.Fatalf("%d redial candidates from expired cards", n)
	}
	if n := len(node.LANDirectory(a.rt, b.id.DeviceID)); n != 0 {
		t.Fatalf("%d LAN devices from expired cards", n)
	}
}

// Z4: no direct connection for a send behind a proxy or in anonymous mode, with a relay-only route, or in the background.
func TestChatDirectIsNotAllowedWhereDialsAreNot(t *testing.T) {
	t.Parallel()
	a := newTestNode(t, cards.Hidden, false, nil, nil)
	a.start(t)
	a.rt.SetCallRoute(route.Auto)
	if !node.DirectChatAllowed(a.rt) {
		t.Fatal("direct is not allowed in the default mode")
	}
	a.rt.SetCallRoute(route.Relay)
	if node.DirectChatAllowed(a.rt) {
		t.Fatal("direct is allowed with a relay-only route")
	}
	a.rt.SetCallRoute(route.Auto)
	if err := a.rt.SetBackground(node.BackgroundSuspended); err != nil {
		t.Fatal(err)
	}
	if node.DirectChatAllowed(a.rt) {
		t.Fatal("direct is allowed while the background is suspended")
	}
}

// K5: behind a proxy (Tor or SOCKS5) and for an anonymous node no direct connection is opened for a send, whatever the call route.
func TestChatDirectIsNotAllowedBehindAProxyOrForAnAnonymousNode(t *testing.T) {
	t.Parallel()
	px := newFakeSocks(t)
	for _, tor := range []bool{false, true} {
		a := newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) { c.Egress = egressTo(px, tor) })
		if node.DirectChatAllowed(a.rt) {
			t.Fatalf("tor=%v: direct is allowed behind a proxy", tor)
		}
	}
	// anonymous by visibility alone: the call route says nothing against a direct connection
	b := newTestNode(t, cards.Anonymous, false, nil, nil)
	b.rt.SetCallRoute(route.Auto)
	if node.DirectChatAllowed(b.rt) {
		t.Fatal("direct is allowed for an anonymous node")
	}
}

// K6: only a device that is not the one asked for counts as a key mismatch; an invalid or expired card of the peer does not.
func TestOpenErrorsMapToAKeyMismatchOnlyForAnotherDevice(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		err  error
		want bool
	}{
		{fmt.Errorf("%w: %w: unexpected device ID", handshake.ErrPeerCard, handshake.ErrDeviceMismatch), true},
		{fmt.Errorf("dial: %w", handshake.ErrKeyBinding), true},
		{fmt.Errorf("%w: card expired", handshake.ErrPeerCard), false},
		{handshake.ErrPeerCard, false},
		{errors.New("timeout"), false},
	} {
		if got := errors.Is(node.KeyMismatch(c.err), chat.ErrKeyMismatch); got != c.want {
			t.Errorf("%v: key mismatch %v, want %v", c.err, got, c.want)
		}
	}
}

// A letter over a session there is arrives within a fraction of a second: it does not wait for the
// next tick of the outbox, which comes every two seconds.
func TestALetterOverALiveSessionDoesNotWaitForTheTick(t *testing.T) {
	t.Parallel()
	queue := newCarrierQueue()
	var mu sync.Mutex
	arrived := map[string]time.Time{}
	a := chatNode(t, cards.Hidden, nil)
	b := newTestNodeWith(t, cards.Visible, true, []carrier.Listener{queue}, nil, func(c *node.Config) {
		c.Chat = true
		c.ChatEvents = chat.Events{Message: func(in chat.Incoming) error {
			mu.Lock()
			arrived[in.Message.Text] = time.Now()
			mu.Unlock()
			return nil
		}}
	})
	b.start(t)
	a.start(t)
	st, err := openChat(t, a, b, queue)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	if err := a.rt.IngestPeerCard(ownCard(t, b, objects.ScopePeer)); err != nil {
		t.Fatal(err)
	}
	if err := b.rt.IngestPeerCard(ownCard(t, a, objects.ScopePeer)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	say := func(text string) time.Duration {
		sent := time.Now()
		if _, err := a.rt.Chat().Send(ctx, [32]byte(b.id.NodeID), &chatpb.PersonalMessageProto{Text: text, Timestamp: time.Now().Unix()}); err != nil {
			t.Fatal(err)
		}
		for ctx.Err() == nil {
			mu.Lock()
			at, ok := arrived[text]
			mu.Unlock()
			if ok {
				return at.Sub(sent)
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("%q did not arrive", text)
		return 0
	}
	say("warm up") // the first letter starts the chat session
	var worst time.Duration
	for i := 0; i < 6; i++ {
		time.Sleep(time.Duration(300+i*170) * time.Millisecond) // not in step with the tick
		worst = max(worst, say(fmt.Sprint("letter ", i)))
	}
	t.Logf("the slowest of six letters over a live session: %v", worst.Round(time.Millisecond))
	if worst > 700*time.Millisecond {
		t.Fatalf("a letter took %v over a live session, want well under the 2 s tick", worst)
	}
}
