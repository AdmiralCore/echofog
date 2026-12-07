package node_test

import (
	"bytes"
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/service"
)

// A stranger who holds nothing but the pointer of an admission queue writes to its owner, and the
// owner's answer comes back; the queue is not told as a word by a contact link.
func TestAStrangerWritesThroughTheAdmissionQueue(t *testing.T) {
	w := newMailboxWorld(t)
	a, b := chatOn(t, w, w.m, w.qF), chatOn(t, w, w.f, w.qM)
	a.intro(t)
	b.intro(t)
	if err := b.rt.IngestPeerCard(w.m.publicCard(t).Env.Raw); err != nil {
		t.Fatal(err)
	}
	relay := w.m.publicCard(t)
	for _, n := range []*mailNode{a, b} {
		if _, err := n.rt.ApplyAnchorList(1, []node.SignedAnchor{{Node: relay.NodeID, HS: [32]byte(relay.HsKey.Key())}}); err != nil {
			t.Fatal(err)
		}
	}
	told := make(chan struct{}, 8)
	a.rt.OnLinkLetter(func([32]byte, bool) { told <- struct{}{} })
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	var anchor [32]byte
	var token [16]byte
	var sum [8]byte
	a.fetch(t, "the admission queue", func() bool {
		var err error
		anchor, token, sum, err = a.rt.AdmitPointer(ctx, "group")
		return err == nil
	})
	if again, same, s, err := a.rt.AdmitPointer(ctx, "group"); err != nil || again != anchor || same != token || s != sum {
		t.Fatalf("the pointer changed with nothing changed: %v", err)
	}
	account := [32]byte(a.id.NodeID)
	if err := b.rt.OfferAdmit(ctx, account, anchor, token, sum); err != nil {
		t.Fatal(err)
	}
	id, err := b.rt.Chat().Send(ctx, account, &chatpb.PersonalMessageProto{Text: "let me in"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 40*time.Second, "the letter left", func() bool {
		b.rt.RetryChat(nil)
		st, _ := b.rt.Chat().Status(id)
		return st == chat.StateMailbox || st == chat.StateDelivered
	})
	a.fetch(t, "the letter of the stranger", func() bool { return a.got("let me in") })
	if _, err := a.rt.Chat().Send(ctx, [32]byte(b.id.NodeID), &chatpb.PersonalMessageProto{Text: "welcome"}); err != nil {
		t.Fatal(err)
	}
	b.fetch(t, "the answer", func() bool { a.rt.RetryChat(nil); return b.got("welcome") })
	select {
	case <-told:
		t.Fatal("a join request was told as a word by a link")
	case <-time.After(time.Second):
	}
}

// The anchor of an admission queue does not learn who writes into it: the deposit comes through a relay,
// under an identity made for it, and the anchor is never dialed directly.
func TestADepositIntoAnAdmissionQueueIsAStrangersToTheAnchor(t *testing.T) {
	if testing.Short() {
		t.Skip("takes real seconds")
	}
	var dials, direct atomic.Int32
	relay := newReachRelay(t, nil)
	anchor := &reachClient{testNode: newTestNodeFull(t, cards.Visible, true, []carrier.Listener{newCarrierQueue()}, nil, nil, nil)}
	anchor.start(t)
	writer := reachClientWith(t, func(cfg *node.Config) {
		cfg.DialContext = func(context.Context, string, string) (net.Conn, error) {
			dials.Add(1)
			return nil, errors.New("the test lets nothing out")
		}
		// the node has the mail client of the delivery: the anchor of the queue is also what it knows
		cfg.MailboxRelays = func() [][32]byte { return [][32]byte{[32]byte(anchor.id.DeviceID)} }
	})
	writer.rt.OnDirectDialForTest(func(c *objects.Card) {
		if c.DeviceID == [32]byte(anchor.id.DeviceID) {
			direct.Add(1)
		}
	})
	spec, ok := service.Builtin(service.Mailbox)
	if !ok {
		t.Fatal("no mailbox service")
	}
	asked := make(chan node.Peer, 16)
	// the writer may use this anchor for its own mail too: only the stream that carries the letter counts
	letter := []byte("let me in, said nobody in particular")
	anchor.rt.Register(spec, func(_ context.Context, p node.Peer, st *mux.Stream) {
		for range 8 {
			f, err := st.ReadFrame()
			if err != nil {
				break
			}
			if bytes.Contains(f.Payload, letter) {
				asked <- p
				break
			}
		}
		_ = st.CloseWrite()
	})
	anchor.join(t, relay)
	writer.join(t, relay)
	card := anchor.publicCard(t)
	if err := writer.rt.IngestPeerCard(card.Env.Raw); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.rt.ApplyAnchorList(1, []node.SignedAnchor{{Node: card.NodeID, HS: [32]byte(card.HsKey.Key())}}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// the anchor of this test takes nothing: only who it saw matters
	err := writer.rt.DepositToAdmitForTest(ctx, card.NodeID, card.DeviceID, [16]byte{1}, letter)
	select {
	case p := <-asked:
		if p.Node == writer.id.NodeID || p.Device == writer.id.DeviceID {
			t.Fatal("the anchor saw the writer itself")
		}
		if p.Path != mux.PathRelay {
			t.Fatalf("the deposit came by the path %v, not through a relay", p.Path)
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("nothing came to the anchor: %v", err)
	}
	time.Sleep(time.Second)
	if n := dials.Load() + direct.Load(); n != 0 {
		t.Fatalf("%d direct dials", n)
	}
}
