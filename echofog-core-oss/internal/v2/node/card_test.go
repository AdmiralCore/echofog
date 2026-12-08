package node_test

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

type mailNode struct {
	*testNode
	mu    sync.Mutex
	texts []string
}

func (n *mailNode) got(s string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, t := range n.texts {
		if t == s {
			return true
		}
	}
	return false
}

// chatOn is a node with chat/2 whose mail anchor is relay; other is where the one anchor of somebody
// else it will ask for its card listens.
func chatOn(t *testing.T, w *mailboxWorld, relay *testNode, other *carrierQueue) *mailNode {
	t.Helper()
	n := &mailNode{}
	n.testNode = newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
		c.Chat = true
		c.MailboxRelays = func() [][32]byte { return [][32]byte{[32]byte(relay.id.DeviceID)} }
		c.MailboxWait = time.Millisecond
		c.ChatEvents = chat.Events{Message: func(in chat.Incoming) error {
			n.mu.Lock()
			defer n.mu.Unlock()
			n.texts = append(n.texts, in.Message.GetText())
			return nil
		}}
	})
	n.start(t)
	if err := n.rt.IngestPeerCard(relay.publicCard(t).Env.Raw); err != nil {
		t.Fatal(err)
	}
	node.SetMailboxClientOpts(n.rt, w.dialOpts(t))
	// an anchor of somebody else is asked for its card at its address: here over memory
	node.SetAnchorDialHook(n.rt, func(node.BootstrapTarget) node.DialOpt {
		pair := memcarrier.NewQUIC()
		other.push(pair.Server)
		return node.DialOpt{Carrier: pair.Client}
	})
	return n
}

// fetch runs rounds of the receiver of n until done.
func (n *mailNode) fetch(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = node.MailboxReceiverTick(n.rt, ctx)
		cancel()
		time.Sleep(50 * time.Millisecond)
	}
}

func (n *mailNode) intro(t *testing.T) *chatpb.Intro {
	t.Helper()
	var in *chatpb.Intro
	n.fetch(t, "the account card", func() bool {
		var err error
		in, err = n.rt.AccountIntro()
		return err == nil
	})
	return in
}

// Two accounts on different relays and without a session: B has the introduction of A and writes
// first, A is away and later reads it, learns B from the letter and answers into B's queues.
func TestAccountsOnDifferentAnchorsWriteToEachOtherByIntroductions(t *testing.T) {
	w := newMailboxWorld(t)
	a, b := chatOn(t, w, w.m, w.qF), chatOn(t, w, w.f, w.qM)
	ia := a.intro(t)
	b.intro(t)
	if err := node.OfferIntro(b.rt, [32]byte(a.id.NodeID), ia); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("д", 100)
	id, err := b.rt.Chat().Send(context.Background(), [32]byte(a.id.NodeID), &chatpb.PersonalMessageProto{Text: long})
	if err != nil {
		t.Fatal(err)
	}
	// no session joins A and B: the letter goes into a mailbox queue
	waitFor(t, 40*time.Second, "B handed the letter to a mailbox", func() bool {
		b.rt.RetryChat(nil)
		st, _ := b.rt.Chat().Status(id)
		return st == chat.StateMailbox || st == chat.StateDelivered
	})
	a.fetch(t, "the letter of B", func() bool { return a.got(long) })
	_, err = a.rt.Chat().Send(context.Background(), [32]byte(b.id.NodeID), &chatpb.PersonalMessageProto{Text: "answer"})
	if err != nil {
		t.Fatal(err)
	}
	b.fetch(t, "the answer of A", func() bool { a.rt.RetryChat(nil); return b.got("answer") })
	b.fetch(t, "A confirmed the first letter", func() bool {
		a.rt.RetryChat(nil)
		st, _ := b.rt.Chat().Status(id)
		return st == chat.StateDelivered
	})
}

// A is away and B has only A's personal link: B writes into the queue of the link, A reads it later
// and answers, and from then on B writes into A's own private queue.
func TestAPersonalLinkIsWrittenToWhileItsNodeIsAway(t *testing.T) {
	w := newMailboxWorld(t)
	a, b := chatOn(t, w, w.m, w.qF), chatOn(t, w, w.f, w.qM)
	ia := a.intro(t)
	b.intro(t)
	var raw []byte
	a.fetch(t, "the queue of the link", func() bool {
		var err error
		raw, err = a.rt.LinkIntro("pass:test", time.Now().Add(48*time.Hour), false)
		return err == nil
	})
	li, err := chatpb.ParseLinkIntro(raw)
	if err != nil {
		t.Fatal(err)
	}
	account := [32]byte(a.id.NodeID)
	if err := b.rt.OfferLink(account, li); err != nil {
		t.Fatal(err)
	}
	if q := node.PrivateQueueOf(b.rt, account); !bytes.Equal(q, li.GetQueue().GetQueue()) {
		t.Fatalf("B writes to %x, not into the queue of the link", q)
	}
	id, err := b.rt.Chat().Send(context.Background(), account, &chatpb.PersonalMessageProto{Text: "by the link"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 40*time.Second, "B handed the letter to a mailbox", func() bool {
		b.rt.RetryChat(nil)
		st, _ := b.rt.Chat().Status(id)
		return st == chat.StateMailbox || st == chat.StateDelivered
	})
	a.fetch(t, "the letter of B", func() bool { return a.got("by the link") })
	if _, err := a.rt.Chat().Send(context.Background(), [32]byte(b.id.NodeID), &chatpb.PersonalMessageProto{Text: "answer"}); err != nil {
		t.Fatal(err)
	}
	b.fetch(t, "the answer of A", func() bool { a.rt.RetryChat(nil); return b.got("answer") })
	if q := node.PrivateQueueOf(b.rt, account); !bytes.Equal(q, ia.GetPrivate().GetQueue()) {
		t.Fatalf("after the answer B writes to %x, not into the private queue of A", q)
	}
	// the first introduction that came into the queue of a personal link ends it
	if n := len(a.rt.MailReceiver().Current(mailbox.RoleLink, "pass:test")); n != 0 {
		t.Fatalf("%d queues of the used link are still read", n)
	}
}

// A letter by a link is told with the kind of the link; a revoked public link is a new queue, and
// what goes into the old one is not read.
func TestALinkLetterIsToldWithItsKindAndARevokedQueueIsNotRead(t *testing.T) {
	w := newMailboxWorld(t)
	a, b := chatOn(t, w, w.m, w.qF), chatOn(t, w, w.f, w.qM)
	a.intro(t)
	b.intro(t)
	var mu sync.Mutex
	var told []bool
	var late bool
	a.rt.OnLinkLetter(func(from [32]byte, public bool) {
		mu.Lock()
		defer mu.Unlock()
		late = late || a.got("by the public link")
		if from == [32]byte(b.id.NodeID) {
			told = append(told, public)
		}
	})
	link := func() *chatpb.LinkIntro {
		raw, err := a.rt.LinkIntro("contact", time.Now().Add(48*time.Hour), true)
		if err != nil {
			t.Fatal(err)
		}
		li, err := chatpb.ParseLinkIntro(raw)
		if err != nil {
			t.Fatal(err)
		}
		return li
	}
	first := link()
	account := [32]byte(a.id.NodeID)
	if err := b.rt.OfferLink(account, first); err != nil {
		t.Fatal(err)
	}
	if _, err := b.rt.Chat().Send(context.Background(), account, &chatpb.PersonalMessageProto{Text: "by the public link"}); err != nil {
		t.Fatal(err)
	}
	a.fetch(t, "the letter by the link", func() bool { b.rt.RetryChat(nil); return a.got("by the public link") })
	waitFor(t, 20*time.Second, "the kind of the link", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(told) > 0
	})
	if !told[0] {
		t.Fatal("told as a personal link")
	}
	mu.Lock()
	if late {
		t.Fatal("told after the letter was handed to the application, too late to let it in")
	}
	mu.Unlock()
	if err := a.rt.CloseLinkQueue("contact"); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(link().GetQueue().GetQueue(), first.GetQueue().GetQueue()) {
		t.Fatal("the new link has the old queue")
	}
}

// After the public link is revoked a letter into its old queue is not taken.
func TestALetterIntoTheQueueOfARevokedLinkIsNotTaken(t *testing.T) {
	w := newMailboxWorld(t)
	a, b := chatOn(t, w, w.m, w.qF), chatOn(t, w, w.f, w.qM)
	a.intro(t)
	b.intro(t)
	raw, err := a.rt.LinkIntro("contact", time.Now().Add(48*time.Hour), true)
	if err != nil {
		t.Fatal(err)
	}
	li, err := chatpb.ParseLinkIntro(raw)
	if err != nil {
		t.Fatal(err)
	}
	account := [32]byte(a.id.NodeID)
	if err := b.rt.OfferLink(account, li); err != nil {
		t.Fatal(err)
	}
	if err := a.rt.CloseLinkQueue("contact"); err != nil {
		t.Fatal(err)
	}
	id, err := b.rt.Chat().Send(context.Background(), account, &chatpb.PersonalMessageProto{Text: "by the old link"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 40*time.Second, "B handed the letter to a mailbox", func() bool {
		b.rt.RetryChat(nil)
		st, _ := b.rt.Chat().Status(id)
		return st == chat.StateMailbox
	})
	for until := time.Now().Add(4 * time.Second); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = node.MailboxReceiverTick(a.rt, ctx)
		cancel()
	}
	if a.got("by the old link") {
		t.Fatal("a letter into the revoked queue was taken")
	}
}

// The queue of a space comes with the anchors of this node, and the real card of a group pass leaves
// room for them in a record.
func TestTheMailPartOfASpaceFitsARecordWithTheCardOfItsPass(t *testing.T) {
	w := newMailboxWorld(t)
	a := &mailNode{}
	a.testNode = newTestNodeFull(t, cards.Hidden, false, nil, nil,
		func(cc *cards.Config) { cc.Listeners = nil },
		func(cfg *node.Config) {
			m, err := access.New(access.Config{KV: cfg.Store.Store(access.Namespace), Cards: cfg.Cards, NoListener: true})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(m.Close)
			cfg.Access, cfg.Chat = m, true
			cfg.MailboxRelays = func() [][32]byte { return [][32]byte{[32]byte(w.m.id.DeviceID)} }
			cfg.MailboxWait = time.Millisecond
		})
	a.start(t)
	if err := a.rt.IngestPeerCard(w.m.publicCard(t).Env.Raw); err != nil {
		t.Fatal(err)
	}
	node.SetMailboxClientOpts(a.rt, w.dialOpts(t))
	var q *chatpb.QueueRef
	var anchors []objects.Anchor
	a.fetch(t, "the queue of the space", func() bool {
		anchors, q, _, _ = a.rt.SpaceMail("space-1")
		return q != nil
	})
	n, err := node.GroupCardLen(a.rt, context.Background(), "space-1")
	if err != nil {
		t.Fatal(err)
	}
	ext := convlog.ReachExt{SealKey: make([]byte, 32), Queue: &convlog.ReachQueue{Anchor: q.Anchor, Queue: q.Queue, NotAfter: q.NotAfter}}
	for range 2 { // as with two anchors
		x := anchors[0]
		ext.Anchors = append(ext.Anchors, &convlog.ReachAnchor{Node: x.Node[:], Hs: x.HS[:]})
	}
	body := convlog.EncodeReachBodyExt(make([]byte, n), make([]byte, 16), make([]byte, 32), q.NotAfter, ext)
	t.Logf("card %d, record %d", n, len(body))
	if len(body) > convlog.MaxReachBody {
		t.Fatalf("a record of %d bytes with a card of %d", len(body), n)
	}
	if err := a.rt.CloseSpaceQueue("space-1"); err != nil {
		t.Fatal(err)
	}
}

// A used personal link also ends its pass; the queue of a contact link stays.
func TestAUsedPersonalLinkEndsItsPass(t *testing.T) {
	t.Parallel()
	var m *access.Manager
	n := newTestNodeFull(t, cards.Hidden, false, nil, nil,
		func(cc *cards.Config) { cc.Listeners = nil },
		func(cfg *node.Config) {
			var err error
			if m, err = access.New(access.Config{KV: cfg.Store.Store(access.Namespace), Cards: cfg.Cards, NoListener: true}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(m.Close)
			cfg.Access, cfg.Chat = m, true
		})
	n.start(t)
	minted, err := m.Mint(context.Background(), access.MintOptions{})
	if err != nil {
		t.Fatal(err)
	}
	node.EndPersonalLink(n.rt, "pass:"+minted.PassID.String())
	list, err := m.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range list {
		if in.ID == minted.PassID && in.State == access.Active {
			t.Fatal("the pass of the used link still lets in")
		}
	}
}

// The first personal invitation of a node already carries the intro: its queue is made while the
// link is being made, not some rounds later.
func TestAPersonalInvitationOfANodeCarriesTheIntroAtOnce(t *testing.T) {
	w := newMailboxWorld(t)
	a := &mailNode{}
	var m *access.Manager
	a.testNode = newTestNodeFull(t, cards.Hidden, false, nil, nil,
		func(cc *cards.Config) { cc.Listeners = nil },
		func(cfg *node.Config) {
			var err error
			if m, err = access.New(access.Config{KV: cfg.Store.Store(access.Namespace), Cards: cfg.Cards, NoListener: true}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(m.Close)
			cfg.Access, cfg.Chat = m, true
			cfg.MailboxRelays = func() [][32]byte { return [][32]byte{[32]byte(w.m.id.DeviceID)} }
			cfg.MailboxWait = time.Millisecond
		})
	a.start(t)
	if err := a.rt.IngestPeerCard(w.m.publicCard(t).Env.Raw); err != nil {
		t.Fatal(err)
	}
	node.SetMailboxClientOpts(a.rt, w.dialOpts(t))
	a.intro(t)
	svc, err := links.New(links.Config{Inviter: m, Intros: a.rt, Clock: a.rt.Clock()})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		inv, err := svc.Invite(context.Background(), access.MintOptions{})
		if err != nil {
			t.Fatal(err)
		}
		pv, err := svc.Open(inv.URL)
		if err != nil || pv.Intro == nil {
			t.Fatalf("the invitation has no intro: %v", err)
		}
	}
}

// Of an introduction whose letter has not opened only the keys are kept: the queue the account
// announced is where it is written to.
func TestAnIntroductionWithoutQueuesLeavesTheAnnouncedOne(t *testing.T) {
	w := newMailboxWorld(t)
	a, b := chatOn(t, w, w.m, w.qF), chatOn(t, w, w.f, w.qM)
	announced := chat.MailTarget{Relay: [32]byte{1}, NotAfter: time.Now().Add(time.Hour)}
	got, err := node.AddressesWithKeysAlone(b.rt, [32]byte(a.id.NodeID), a.intro(t), announced)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Private) != 1 || got.Private[0].Relay != announced.Relay || len(got.Recovery) != 0 {
		t.Fatalf("addresses: %+v", got)
	}
}

// A personal link is told of once however many letters of one answer came into its queue; of the
// letters of link queues that wait to be opened the oldest go first when there are too many.
func TestTheLettersOfLinkQueuesThatWait(t *testing.T) {
	t.Parallel()
	n := newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) { c.Chat = true })
	var told []byte
	n.rt.OnLinkLetter(func(account [32]byte, _ bool) { told = append(told, account[0]) })
	introduce := func(name string, from byte) { node.LinkIntroduced(n.rt, [32]byte{from}, []byte(name+string(from))) }
	fetched := func(name string, from byte) { node.LinkFetched(n.rt, name, []byte(name+string(from))) }
	for _, from := range []byte{1, 2} {
		fetched("pass:aa", from)
		fetched("contact", from+10)
	}
	for _, from := range []byte{1, 2} {
		introduce("pass:aa", from)
		introduce("contact", from+10)
	}
	if !bytes.Equal(told, []byte{1, 11, 12}) {
		t.Fatalf("told of %v", told)
	}
	told = nil
	fetched("contact", 20)
	for i := 0; i < 256; i++ { // with the first one, one too many
		node.LinkFetched(n.rt, "contact", []byte{byte(i), byte(i >> 8), 'x'})
	}
	introduce("contact", 20)
	node.LinkIntroduced(n.rt, [32]byte{30}, []byte{0, 0, 'x'})
	node.LinkIntroduced(n.rt, [32]byte{31}, []byte{255, 0, 'x'})
	if !bytes.Equal(told, []byte{30, 31}) {
		t.Fatalf("after too many: %v", told)
	}
}
