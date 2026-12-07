package node_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/node"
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
