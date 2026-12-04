package node_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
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
