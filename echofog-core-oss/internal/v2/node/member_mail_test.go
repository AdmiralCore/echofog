package node_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/pkg/api/v2api"
)

// spaceOf takes the letters of the members of a space for n.
type spaceOf struct{ n *mailNode }

func (spaceOf) Member([32]byte) bool { return true }

func (s spaceOf) TakeMember(_ context.Context, _ [32]byte, m *chatpb.PersonalMessageProto) error {
	s.n.mu.Lock()
	defer s.n.mu.Unlock()
	s.n.texts = append(s.n.texts, string(m.GetConvEvent()))
	return nil
}

// memberNode is a client in a space whose anchor is its entry node a.
func memberNode(t *testing.T, w *mailboxWorld, a *testNode) *mailNode {
	t.Helper()
	n := &mailNode{}
	var rt *node.Runtime
	ready := make(chan struct{})
	n.testNode = newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
		c.Chat, c.ChatMembers = true, spaceOf{n}
		c.NoVolunteerAnchors = true
		c.MailboxRelays = func() [][32]byte {
			<-ready
			return v2api.MailboxRelays(rt)
		}
		c.MailboxWait = time.Millisecond
	})
	rt = n.testNode.rt
	close(ready)
	n.start(t)
	joinEntry(t, w, n.rt, a)
	return n
}

// The record of a member names the anchors of the member by node ID and handshake key. A writes to B,
// who is away and whose anchor is not the one A writes through: the letter lies down there and B reads
// it on return.
func TestALetterToAnAbsentMemberLiesDownOnTheAnchorItsRecordNames(t *testing.T) {
	w := newEntryWorld(t)
	a, b := memberNode(t, w, w.f), memberNode(t, w, w.m)
	// A holds the card of the anchor of B, as one who wrote to a contact there does
	if err := a.rt.IngestPeerCard(w.m.publicCard(t).Env.Raw); err != nil {
		t.Fatal(err)
	}
	var (
		anchors      []objects.Anchor
		queue        *chatpb.QueueRef
		sealKey, kem []byte
	)
	b.fetch(t, "the queue of the space", func() bool {
		anchors, queue, sealKey, kem = b.rt.SpaceMail("space-1")
		return len(anchors) == 1 && queue != nil && len(sealKey) > 0
	})
	if !bytes.Equal(queue.GetAnchor(), anchors[0].Node[:]) || anchors[0].Node == [32]byte(w.m.id.DeviceID) {
		t.Fatalf("the record names the anchor %x, queue on %x", anchors[0].Node[:4], queue.GetAnchor()[:4])
	}
	if err := b.rt.SetBackground(node.BackgroundSuspended); err != nil {
		t.Fatal(err)
	}
	to := chat.MemberAddress{Node: [32]byte(b.id.NodeID), SealKey: sealKey, KEM: kem, Queues: []chat.MailTarget{{
		Relay: anchors[0].Node, HS: anchors[0].HS[:], Queue: [16]byte(queue.GetQueue()),
		NotAfter: time.Unix(int64(queue.GetNotAfter()), 0)}}}
	var err error
	waitFor(t, 20*time.Second, "the letter in the mailbox", func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err = a.rt.Chat().SendMember(ctx, to, &chatpb.PersonalMessageProto{ConvEvent: []byte("to a member")}); err != nil {
			t.Log(err)
		}
		return err == nil
	})
	if err := b.rt.SetBackground(node.BackgroundForeground); err != nil {
		t.Fatal(err)
	}
	node.SetMailboxClientOpts(b.rt, w.dialOpts(t))
	b.fetch(t, "the letter to a member", func() bool { return b.got("to a member") })
}

// A card is taken for an anchor of a member only when it is of both the node and the handshake key
// the record names: a record with another key does not send letters to the card kept for that node.
func TestTheCardOfAMemberAnchorIsNotTakenForAnotherHandshakeKey(t *testing.T) {
	w := newEntryWorld(t)
	a := memberNode(t, w, w.f)
	card := w.m.publicCard(t)
	if err := a.rt.IngestPeerCard(card.Env.Raw); err != nil {
		t.Fatal(err)
	}
	hs := card.HsKey.Key()
	if device, _, ok := node.NamedRelay(a.rt, card.NodeID, hs, nil); !ok || device != card.DeviceID {
		t.Fatal("the card the record names is not found")
	}
	other := bytes.Clone(hs)
	other[0] ^= 1
	for _, k := range [][]byte{other, hs[:31], nil} {
		if _, _, ok := node.NamedRelay(a.rt, card.NodeID, k, nil); ok {
			t.Fatalf("the card is taken for the handshake key %x", k)
		}
	}
}

// A writes to B, who is away, and holds no card of the anchor of B: the card the record carries is
// verified, kept and used.
func TestALetterToAnAbsentMemberGoesByTheCardItsRecordCarries(t *testing.T) {
	w := newEntryWorld(t)
	a, b := memberNode(t, w, w.f), memberNode(t, w, w.m)
	var (
		anchors      []objects.Anchor
		queue        *chatpb.QueueRef
		sealKey, kem []byte
	)
	b.fetch(t, "the queue of the space", func() bool {
		anchors, queue, sealKey, kem = b.rt.SpaceMail("space-1")
		return len(anchors) == 1 && queue != nil && len(sealKey) > 0
	})
	card := b.rt.AnchorCard(anchors[0].Node)
	if len(card) == 0 {
		t.Fatal("B has no card of its anchor to put in the record")
	}
	if err := b.rt.SetBackground(node.BackgroundSuspended); err != nil {
		t.Fatal(err)
	}
	to := chat.MemberAddress{Node: [32]byte(b.id.NodeID), SealKey: sealKey, KEM: kem, Queues: []chat.MailTarget{{
		Relay: anchors[0].Node, HS: anchors[0].HS[:], Offered: card, Queue: [16]byte(queue.GetQueue()),
		NotAfter: time.Unix(int64(queue.GetNotAfter()), 0)}}}
	waitFor(t, 20*time.Second, "the letter in the mailbox", func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := a.rt.Chat().SendMember(ctx, to, &chatpb.PersonalMessageProto{ConvEvent: []byte("by the card")})
		if err != nil {
			t.Log(err)
		}
		return err == nil
	})
	if err := b.rt.SetBackground(node.BackgroundForeground); err != nil {
		t.Fatal(err)
	}
	node.SetMailboxClientOpts(b.rt, w.dialOpts(t))
	b.fetch(t, "the letter to a member", func() bool { return b.got("by the card") })
}

// A card a record carries is taken only for the node and the handshake key it is of.
func TestACardOfAnotherMemberAnchorIsNotKeptFromARecord(t *testing.T) {
	w := newEntryWorld(t)
	a := memberNode(t, w, w.f)
	card := w.m.publicCard(t)
	hs := card.HsKey.Key()
	other := card.NodeID
	other[0] ^= 1
	if _, _, ok := node.NamedRelay(a.rt, other, hs, card.Env.Raw); ok {
		t.Fatal("the card of another node is taken")
	}
	if _, _, ok := node.NamedRelay(a.rt, card.NodeID, hs, nil); ok {
		t.Fatal("a card that was refused is in the book")
	}
	broken := bytes.Clone(card.Env.Raw)
	broken[len(broken)-1] ^= 1
	if _, _, ok := node.NamedRelay(a.rt, card.NodeID, hs, broken); ok {
		t.Fatal("a card with a broken signature is taken")
	}
	if device, _, ok := node.NamedRelay(a.rt, card.NodeID, hs, card.Env.Raw); !ok || device != card.DeviceID {
		t.Fatal("the card the record carries is not taken")
	}
	if _, _, ok := node.NamedRelay(a.rt, card.NodeID, hs, nil); !ok {
		t.Fatal("the card taken from a record is not kept")
	}
}
