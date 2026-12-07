package node_test

import (
	"context"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/pkg/api/v2api"
)

// serverAnchor is an anchor as the stand runs one: a server with the relay and mailbox roles.
func serverAnchor(t *testing.T, q *carrierQueue) *testNode {
	t.Helper()
	return newTestNodeFull(t, cards.Visible, true, []carrier.Listener{q}, nil, func(c *cards.Config) {
		c.Role, c.Flags = objects.RoleServer, objects.FlagMailbox|objects.FlagRelay
	}, func(c *node.Config) {
		c.Profile = node.Profile{Platform: node.PlatformServer, Roles: []node.Role{node.RoleRelay, node.RoleMailbox}}
	})
}

// entryClient is a client whose anchors are only its entry nodes: no signed list, and the relays it
// deposits and keeps its queues with are those it holds a session with, as the app composes them.
func entryClient(t *testing.T, w *mailboxWorld, only ...*testNode) *mailNode {
	t.Helper()
	return entryClientWith(t, w, nil, only...)
}

// entryClientWith is entryClient with a change of the configuration.
func entryClientWith(t *testing.T, w *mailboxWorld, mutate func(*node.Config), only ...*testNode) *mailNode {
	t.Helper()
	n := &mailNode{}
	var rt *node.Runtime
	var mu sync.Mutex
	n.testNode = newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
		c.Chat = true
		c.NoVolunteerAnchors = true
		c.MailboxRelays = func() [][32]byte {
			mu.Lock()
			defer mu.Unlock()
			return v2api.MailboxRelays(rt)
		}
		c.MailboxWait = time.Millisecond
		c.ChatEvents = chat.Events{Message: func(in chat.Incoming) error {
			n.mu.Lock()
			defer n.mu.Unlock()
			n.texts = append(n.texts, in.Message.GetText())
			return nil
		}}
		if mutate != nil {
			mutate(c)
		}
	})
	mu.Lock()
	rt = n.testNode.rt
	mu.Unlock()
	n.start(t)
	if len(only) == 0 {
		only = []*testNode{w.f, w.m}
	}
	for _, a := range only {
		joinEntry(t, w, n.rt, a)
	}
	if got := v2api.MailboxRelays(n.rt); len(got) != len(only) {
		t.Fatalf("mailbox relays %d, candidates %+v", len(got), n.rt.RelayCandidates())
	}
	return n
}

// joinEntry joins an entry node the way the bootstrap does with the line of one: a first dial that
// proves the device and brings its card, then the session with that card. Nothing else is told to the
// node, and its mailbox client dials with the options of production.
func joinEntry(t *testing.T, w *mailboxWorld, rt *node.Runtime, a *testNode) {
	t.Helper()
	q := w.qF
	if a == w.m {
		q = w.qM
	}
	carrierTo := func() mux.Carrier {
		pair := memcarrier.NewQUIC()
		q.push(pair.Server)
		return pair.Client
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	card := a.publicCard(t)
	dev := node.DeviceID(a.id.DeviceID)
	res, err := rt.DialBootstrap(ctx, node.BootstrapTarget{Addr: card.Addrs()[0], Mask: card.Body.GetMaskKeys()[0].GetKey(), Expected: &dev},
		node.DialOpt{Carrier: carrierTo()})
	if err != nil {
		t.Fatalf("the entry node: %v", err)
	}
	if _, _, err := rt.Session(ctx, dev, node.DialOpt{Card: res.Card, Carrier: carrierTo()}); err != nil {
		t.Fatalf("a session with the entry node: %v", err)
	}
}

func newEntryWorld(t *testing.T) *mailboxWorld {
	t.Helper()
	w := &mailboxWorld{qF: newCarrierQueue(), qM: newCarrierQueue()}
	w.f, w.m = serverAnchor(t, w.qF), serverAnchor(t, w.qM)
	w.f.start(t)
	w.m.start(t)
	// an anchor reaches the other one over memory, at the address of the card it was given
	node.AllowRelayCardAddrs(func(netip.Addr) bool { return true })
	hook := func(card *objects.Card) node.DialOpt {
		q := w.qF
		if card.DeviceID == [32]byte(w.m.id.DeviceID) {
			q = w.qM
		}
		pair := memcarrier.NewQUIC()
		q.push(pair.Server)
		return node.DialOpt{Card: card, Carrier: pair.Client}
	}
	node.SetMailboxDialHook(w.f.rt, hook)
	node.SetMailboxDialHook(w.m.rt, hook)
	return w
}

// knows tells n the cards of the anchors beside what its entry join gave it.
func knows(t *testing.T, n *mailNode, w *mailboxWorld) {
	t.Helper()
	for _, a := range []*testNode{w.f, w.m} {
		if err := n.rt.IngestPeerCard(a.publicCard(t).Env.Raw); err != nil {
			t.Fatal(err)
		}
	}
}

// sendAway sends from a to b, which has told a where it receives mail and then went away.
func sendAway(t *testing.T, a, b *mailNode) [16]byte {
	t.Helper()
	a.intro(t) // the letter names A to B: without a session B learns A from it
	if err := node.OfferIntro(a.rt, [32]byte(b.id.NodeID), b.intro(t)); err != nil {
		t.Fatal(err)
	}
	if err := b.rt.SetBackground(node.BackgroundSuspended); err != nil {
		t.Fatal(err)
	}
	id, err := a.rt.Chat().Send(context.Background(), [32]byte(b.id.NodeID), &chatpb.PersonalMessageProto{Text: "are you there"})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func reaches(t *testing.T, n *mailNode, id [16]byte, want chat.State) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		n.rt.RetryChat(nil)
		st, why, _ := n.rt.Chat().Detail(id)
		if st == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the letter: state %v, reason %q, want %v", st, why, want)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// B goes away; the letter of A, which knows its anchors only as its entry nodes, lies down on one and
// B reads it on return.
func TestALetterToAnAbsentContactLiesDownOnAnEntryAnchor(t *testing.T) {
	w := newEntryWorld(t)
	a, b := entryClient(t, w), entryClient(t, w)
	knows(t, b, w)
	id := sendAway(t, a, b)
	reaches(t, a, id, chat.StateMailbox)
	if err := b.rt.SetBackground(node.BackgroundForeground); err != nil {
		t.Fatal(err)
	}
	// the sessions ended with the suspension: B dials its anchors anew, here over memory
	node.SetMailboxClientOpts(b.rt, w.dialOpts(t))
	b.fetch(t, "the letter of A", func() bool { return b.got("are you there") })
}

// A client whose anchors are its entry nodes can tell its contacts where they are.
func TestAClientJoinedThroughItsEntryNodesNamesThemAsItsAnchors(t *testing.T) {
	w := newEntryWorld(t)
	n := entryClient(t, w)
	n.intro(t)
	if got := len(n.rt.MailAnchors()); got != 2 {
		t.Fatalf("anchors in the account card: %d, want 2", got)
	}
}

// The anchors lost all they stored: the letter is not told to lie anywhere, its address is stale.
func TestAnEmptiedEntryAnchorMakesTheAddressStale(t *testing.T) {
	w := newEntryWorld(t)
	a, b := entryClient(t, w), entryClient(t, w)
	knows(t, b, w)
	b.intro(t)
	id := func() [16]byte {
		in := b.intro(t)
		if err := b.rt.SetBackground(node.BackgroundSuspended); err != nil {
			t.Fatal(err)
		}
		for _, anchor := range []*testNode{w.f, w.m} {
			empty(t, anchor)
		}
		if err := node.OfferIntro(a.rt, [32]byte(b.id.NodeID), in); err != nil {
			t.Fatal(err)
		}
		id, err := a.rt.Chat().Send(context.Background(), [32]byte(b.id.NodeID), &chatpb.PersonalMessageProto{Text: "gone"})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}()
	reaches(t, a, id, chat.StateStale)
}

// empty drops all the mailbox relay of n has stored, as a restart on an empty disk does.
func empty(t *testing.T, n *testNode) {
	t.Helper()
	kv := n.store.Store(node.MailboxNamespace)
	for {
		page, err := kv.Scan(nil, 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			return
		}
		for _, e := range page {
			if err := kv.Delete(e.Key); err != nil {
				t.Fatal(err)
			}
		}
	}
}
