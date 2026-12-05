package chat

import (
	"context"
	"slices"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// A receipt or a letter that is given up by its age and that starts the chat session must not take the
// start with it either: what waits behind it, or is written later, still arrives.
func TestWhatFollowsAGivenUpStartStillArrives(t *testing.T) {
	receipt := &chatpb.PersonalMessageProto{Control: &chatpb.Control{Kind: &chatpb.Control_Delivered{
		Delivered: &chatpb.Receipt{Ids: [][]byte{make([]byte, 16)}}}}}
	for _, c := range []struct {
		name          string
		first         *chatpb.PersonalMessageProto
		behindAt, end time.Duration
		boxed         bool // the first lies in a mailbox that loses it with its term
	}{
		{name: "a receipt, written later", first: receipt, end: 25 * time.Hour},
		{name: "a receipt, waiting behind it", first: receipt, behindAt: time.Hour, end: 25 * time.Hour},
		{name: "an old letter, written later", first: text("old"), end: outboxLife + time.Hour},
		{name: "an old letter, waiting behind it", first: text("old"), behindAt: 6 * 24 * time.Hour, end: outboxLife + time.Hour},
		{name: "an old letter lost by its mailbox", first: text("old"), end: outboxLife + time.Hour, boxed: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			a, b := w.newPeer(), w.newPeer()
			w.down[b.self.Device], w.mailDown = true, !c.boxed
			if _, err := a.svc.Send(context.Background(), b.self.Node, c.first); err != nil {
				t.Fatal(err)
			}
			w.later(a, 0)
			left := c.end
			if c.behindAt > 0 {
				w.later(a, c.behindAt)
				w.send(a, b, "after it")
				w.later(a, 0)
				left -= c.behindAt
			}
			w.later(a, left)
			w.mail[b.self.Node] = nil
			w.down[b.self.Device], w.mailDown = false, false
			if c.behindAt == 0 {
				w.send(a, b, "after it")
			}
			for range 12 {
				w.later(a, 10*time.Minute)
				w.later(b, time.Second)
			}
			if !slices.Contains(b.texts(), "after it") {
				t.Fatalf("the letter did not come: %q", b.texts())
			}
		})
	}
}

// An announcement that lies in the mailbox when its time is over can still start the session there: the
// session is not started anew for it.
func TestAnAnnouncementInTheMailboxDoesNotStartTheSessionAnew(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	w.down[b.self.Device] = true
	if _, err := a.svc.Send(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{Metadata: `fogcall2:{"v":1,"k":"alive","r":"room"}`}); err != nil {
		t.Fatal(err)
	}
	w.later(a, 0)
	if len(w.mail[b.self.Node]) != 1 {
		t.Fatalf("%d deposits", len(w.mail[b.self.Node]))
	}
	w.later(a, 2*time.Minute)
	if n := a.svc.Stats().Outbox; n != 0 {
		t.Fatalf("%d items left", n)
	}
	if kept, _ := a.st.Store("v2/chat/outbox").Has(anewKey(b.self.Node)); kept || a.svc.fresh[b.self.Node] {
		t.Fatal("the session is to be started anew although its start lies in the mailbox")
	}
	w.drain(b)
	w.down[b.self.Device] = false
	w.send(a, b, "after it")
	w.later(a, 10*time.Minute)
	if !slices.Contains(b.texts(), "after it") {
		t.Fatalf("the letter did not come: %q", b.texts())
	}
}
