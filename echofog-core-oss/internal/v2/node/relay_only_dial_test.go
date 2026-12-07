package node_test

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// closedClient is a client without a listener which counts what it dials itself.
func closedClient(t *testing.T, dials *atomic.Int32, got func(string)) *reachClient {
	t.Helper()
	return reachClientWith(t, func(cfg *node.Config) {
		cfg.DialContext = func(context.Context, string, string) (net.Conn, error) {
			dials.Add(1)
			return nil, errors.New("the test lets nothing out")
		}
		cfg.ChatEvents = chat.Events{Message: func(in chat.Incoming) error {
			got(in.Message.Text)
			return nil
		}}
	})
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
	owner, guest := closedClient(t, &ownerDials, hears), closedClient(t, &dials, hears)
	owner.rt.SetCallRoute(route.Relay)
	guest.rt.SetCallRoute(route.Relay)
	owner.join(t, relay)

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	link, _, err := owner.rt.ReachLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	card, secret := openLink(t, link)
	dial := func(to *testNode, card *objects.Card, secret []byte) error {
		dctx, dcancel := context.WithTimeout(ctx, 15*time.Second)
		defer dcancel()
		_, _, err := guest.rt.Session(dctx, to.id.DeviceID, node.DialOpt{Card: card, AccessSecret: secret, Explicit: true})
		return err
	}
	// a contact whose card names an address, so that there is something to dial directly
	listed := newTestNodeFull(t, cards.Visible, false, nil, nil, nil, nil)
	listed.start(t)
	direct := listed.peerCard(t)
	if len(direct.Addrs()) == 0 {
		t.Fatal("the card names no address: the test proves nothing")
	}
	refused := func(when string) {
		t.Helper()
		if err := dial(listed, direct, nil); !errors.Is(err, node.ErrRelayRequired) {
			t.Errorf("%s: %v, want relay-required", when, err)
		}
		if n := dials.Load(); n != 0 {
			t.Fatalf("%s: %d direct dials", when, n)
		}
	}
	refused("with no relay")

	guest.join(t, relay)
	refused("with a relay the contact is not at")
	if err := dial(owner.testNode, card, secret); err != nil {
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

	// the relay is gone: the letter waits
	stop, stopped := context.WithTimeout(ctx, 10*time.Second)
	defer stopped()
	_ = relay.rt.Stop(stop)
	time.Sleep(time.Second)
	send("kept")
	time.Sleep(3 * time.Second)
	if has("kept") || dials.Load() != 0 {
		t.Fatalf("with no relay: arrived=%v, direct dials=%d", has("kept"), dials.Load())
	}

	other := newReachRelay(t, nil)
	owner.join(t, other)
	guest.join(t, other)
	// When the queue tries again is its own affair (pauses that grow, a dead session that lingers); a session that
	// comes up hands it over at once, so the test makes the way first.
	waitFor(t, 120*time.Second, "a way to the contact again", func() bool { return dial(owner.testNode, card, secret) == nil })
	waitFor(t, 150*time.Second, "the kept letter", func() bool { return has("kept") })
	if n := dials.Load() + ownerDials.Load(); n != 0 {
		t.Fatalf("%d direct dials", n)
	}
}

// What a card says of its owner decides nothing: a person who calls their node a server is not dialed either. Only a
// dial of an entry node, or of another node this one works through, goes out itself.
func TestARelayOnlyRouteDoesNotBelieveTheRoleOfACard(t *testing.T) {
	var dials atomic.Int32
	var contacts, mail atomic.Pointer[[][32]byte]
	guest := reachClientWith(t, func(cfg *node.Config) {
		cfg.DialContext = func(context.Context, string, string) (net.Conn, error) {
			dials.Add(1)
			return nil, errors.New("the test lets nothing out")
		}
		cfg.MailboxVia = func() [][32]byte {
			if m := mail.Load(); m != nil {
				return *m
			}
			return nil
		}
		cfg.ChatContacts = func() [][32]byte {
			if c := contacts.Load(); c != nil {
				return *c
			}
			return nil
		}
	})
	guest.rt.SetCallRoute(route.Relay)
	server := newTestNodeFull(t, cards.Hidden, false, nil, nil, func(cc *cards.Config) { cc.Role = objects.RoleServer }, nil)
	server.start(t)
	card := server.peerCard(t)
	if card.Role() != objects.RoleServer || len(card.Addrs()) == 0 {
		t.Fatal("not a server card with an address: the test proves nothing")
	}
	dial := func(opt node.DialOpt) error {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		opt.Card = card
		_, _, err := guest.rt.Session(ctx, server.id.DeviceID, opt)
		return err
	}
	refused := func(when string, opt node.DialOpt) {
		t.Helper()
		if err := dial(opt); !errors.Is(err, node.ErrRelayRequired) || dials.Load() != 0 {
			t.Errorf("%s: %v, %d direct dials", when, err, dials.Load())
			dials.Store(0)
		}
	}
	refused("a link the user opened", node.DialOpt{Explicit: true})
	refused("a dial for a person", node.DialOpt{})

	contacts.Store(&[][32]byte{[32]byte(server.id.NodeID)})
	refused("a contact named as an entry node", node.DialOpt{EntryNode: true, ListEntry: true, Explicit: true})

	contacts.Store(&[][32]byte{[32]byte(server.id.NodeID)})
	mail.Store(&[][32]byte{[32]byte(server.id.DeviceID)})
	refused("a contact named as a mail server", node.DialOpt{})
	mail.Store(nil)
	contacts.Store(nil)
	_ = dial(node.DialOpt{EntryNode: true, ListEntry: true, Explicit: true})
	if dials.Load() == 0 {
		t.Error("an entry node was not dialed")
	}
}

// No address the other side named is dialed itself: not the anchors of a contact either. What the node's own DHT
// found is no choice of theirs and is asked as before.
func TestARelayOnlyRouteDialsNoAnchorOfAContactButAsksTheDHT(t *testing.T) {
	var dials atomic.Int32
	var contacts atomic.Pointer[[][32]byte]
	guest := reachClientWith(t, func(cfg *node.Config) {
		cfg.DialContext = func(context.Context, string, string) (net.Conn, error) {
			dials.Add(1)
			return nil, errors.New("the test lets nothing out")
		}
		cfg.ChatContacts = func() [][32]byte {
			if c := contacts.Load(); c != nil {
				return *c
			}
			return nil
		}
	})
	guest.rt.SetCallRoute(route.Relay)
	peer := newTestNodeFull(t, cards.Hidden, false, nil, nil, nil, nil)
	peer.start(t)
	card := peer.peerCard(t)
	addrs := card.Addrs()
	if len(addrs) == 0 || len(card.Body.GetMaskKeys()) == 0 {
		t.Fatal("not a card with an address: the test proves nothing")
	}
	contacts.Store(&[][32]byte{[32]byte(peer.id.NodeID)})
	// an address the country policy lets a bootstrap dial try: a camouflaged one over TCP
	covered := newTestNodeFull(t, cards.Hidden, true, nil, nil, nil, nil)
	covered.start(t)
	var at []*pb.Addr
	for _, a := range covered.peerCard(t).Addrs() {
		if a.GetSuite() == objects.SuiteReality2QUIC {
			a = proto.Clone(a).(*pb.Addr)
			a.Suite = objects.SuiteReality2TCP
			at = append(at, a)
		}
	}
	if len(at) == 0 {
		t.Fatal("no camouflaged address: the test proves nothing")
	}
	anchor := objects.Anchor{Node: [32]byte{1}, HS: [32]byte{2}, Addrs: at}
	copy(anchor.MaskKey[:], card.Body.GetMaskKeys()[0].GetKey()[1:])
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// what a call to a contact dials with: the secret and the anchors the contact gave
	_, _, err := guest.rt.Session(ctx, peer.id.DeviceID, node.DialOpt{Card: card, Explicit: true,
		MeetSecret: make([]byte, 32), Anchors: []objects.Anchor{anchor}})
	if !errors.Is(err, node.ErrRelayRequired) || dials.Load() != 0 {
		t.Errorf("a call through the contact's anchor: %v, %d direct dials", err, dials.Load())
	}

	dials.Store(0)
	if err := guest.rt.DHTPingForTest(ctx, card); err == nil || dials.Load() != 0 {
		t.Errorf("the DHT and a contact: %v, %d direct dials", err, dials.Load())
	}
	contacts.Store(nil)
	dials.Store(0)
	if err := guest.rt.DHTPingForTest(ctx, card); errors.Is(err, node.ErrRelayRequired) || errors.Is(err, dht.ErrUnavailable) {
		// (what is left to stop it is the country policy, as on any route)
		t.Errorf("a node of the DHT was not let through: %v, %d dials", err, dials.Load())
	}
}
