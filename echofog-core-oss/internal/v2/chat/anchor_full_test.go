package chat

import (
	"context"
	"fmt"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
)

// A mailbox with no room is no loss: the letter goes to another one, and when none takes it the sender
// is told so and keeps it.

func TestAFullAnchorSendsTheLetterToTheNextOne(t *testing.T) {
	w, a, b, m := away(t)
	m.set(func() { m.refuse[1] = ErrQueueFull })
	id := w.send(a, b, "next door")
	w.later(a, 0)
	if status(a, id) != StateMailbox || len(m.at(2)) != 1 {
		t.Fatalf("%v, %d on the second", status(a, id), len(m.at(2)))
	}
}

func TestWithEveryAnchorFullTheLetterIsToldAsNotDeliveredAndGoesLaterOnce(t *testing.T) {
	w, a, b, m := away(t)
	m.set(func() { m.refuse[1], m.refuse[2] = ErrQueueFull, ErrQueueFull })
	id := w.send(a, b, "no room")
	w.later(a, 0)
	told := func(when string) {
		t.Helper()
		if st, why, _ := a.svc.Detail(id); st != StateStale || why != "the mailbox of the recipient is unavailable" {
			t.Fatalf("%s: %v %q", when, st, why)
		}
		if got := a.status[id]; got != StateStale {
			t.Fatalf("%s: the window was told %v", when, got)
		}
	}
	told("at once")
	w.later(a, 2*time.Minute)
	told("on the next try")
	a.restart0(w, m)
	if st, _, _ := a.svc.Detail(id); st != StateStale {
		t.Fatalf("after a restart: %v", st)
	}
	if m.reached != 0 || len(m.at(9)) != 0 {
		t.Fatal("a full mailbox was taken for a lost address")
	}
	m.set(func() { delete(m.refuse, 1) })
	w.later(a, 10*time.Minute)
	if status(a, id) != StateMailbox || len(m.at(1)) != 1 || a.status[id] != StateMailbox {
		t.Fatalf("with room again: %v, told %v, %d deposits", status(a, id), a.status[id], len(m.at(1)))
	}
	if b.svc.Receive(context.Background(), m.at(1)[0]) != chatpb.StatusOK {
		t.Fatal("the letter does not open")
	}
	if got := b.texts(); len(got) != 1 {
		t.Fatalf("b got %v", got)
	}
}

// One full and one silent anchor do not make the mailbox full: it is not known.
func TestOneFullAnchorBesideASilentOneIsNotToldAsFull(t *testing.T) {
	w, a, b, m := away(t)
	m.set(func() { m.refuse[1], m.refuse[2] = ErrQueueFull, ErrNotConnected })
	id := w.send(a, b, "unknown")
	w.later(a, 0)
	if st := status(a, id); st != StateWaiting {
		t.Fatalf("%v", st)
	}
}

// A letter that already lies in a mailbox is not undelivered because the daily repeat finds it full.
func TestALetterInAMailboxStaysSoWhenTheRepeatFindsItFull(t *testing.T) {
	w, a, b, m := away(t)
	id := w.send(a, b, "lies there")
	w.later(a, 0)
	m.set(func() { m.refuse[1], m.refuse[2] = ErrQueueFull, ErrQueueFull })
	w.later(a, 25*time.Hour)
	w.later(a, time.Minute)
	if st, why, _ := a.svc.Detail(id); st != StateMailbox || a.status[id] != StateMailbox {
		t.Fatalf("%v %q, told %v", st, why, a.status[id])
	}
}

// A refusal of any kind counts: when every mailbox refuses, the sender is told.
func TestWithEveryAnchorRefusingTheLetterIsToldAsNotDelivered(t *testing.T) {
	w, a, b, m := away(t)
	m.set(func() { m.refuse[1], m.refuse[2] = mailbox.ErrRefused, ErrQueueFull })
	id := w.send(a, b, "refused")
	w.later(a, 0)
	if st, why, _ := a.svc.Detail(id); st != StateStale || why != "the mailbox of the recipient is unavailable" || a.status[id] != StateStale {
		t.Fatalf("%v %q, told %v", st, why, a.status[id])
	}
	if m.reached != 0 {
		t.Fatal("a refusal was taken for a lost address")
	}
}

// After a restart the window knows nothing: the next refused try tells it again.
func TestAfterARestartTheUndeliveredLetterIsToldAgain(t *testing.T) {
	w, a, b, m := away(t)
	m.set(func() { m.refuse[1], m.refuse[2] = ErrQueueFull, ErrQueueFull })
	id := w.send(a, b, "again")
	w.later(a, 0)
	a.restart0(w, m)
	a.evMu.Lock()
	delete(a.status, id)
	a.evMu.Unlock()
	w.later(a, 10*time.Minute)
	if got := a.status[id]; got != StateStale {
		t.Fatalf("the window was told %v", got)
	}
}

// A call signal is of no use later: it is not told as a letter that waits.
func TestARefusedCallSignalIsNotToldAsUndelivered(t *testing.T) {
	w, a, b, m := away(t)
	m.set(func() { m.refuse[1], m.refuse[2] = ErrQueueFull, ErrQueueFull })
	id, err := a.svc.Send(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{Timestamp: 1_800_000_000,
		Call: &chatpb.CallSignal{CallId: "0123456789abcdef", Kind: chatpb.CallKind_CALL_KIND_INVITE, Coordinator: a.self.Device[:]}})
	if err != nil {
		t.Fatal(err)
	}
	w.later(a, 0)
	if st, why, ok := a.svc.Detail(id); !ok || st == StateStale || why == whyFull {
		t.Fatalf("%v %q %v", st, why, ok)
	}
}

// What a direct attempt says meanwhile does not take the place of the reason that is shown.
func TestTheShownReasonIsNotOverwritten(t *testing.T) {
	w, a, b, m := away(t)
	m.set(func() { m.refuse[1], m.refuse[2] = ErrQueueFull, ErrQueueFull })
	id := w.send(a, b, "kept")
	w.later(a, 0)
	a.svc.mu.Lock()
	it := a.svc.items[id]
	a.svc.mu.Unlock()
	a.svc.why(it, whyNotFound)
	if st, why, _ := a.svc.Detail(id); st != StateStale || why != whyFull {
		t.Fatalf("%v %q", st, why)
	}
}

// A letter that waits for a forwarding relay is queued: no mailbox has refused it.
func TestAHeldLetterIsNotToldAsRefused(t *testing.T) {
	w, a, b, m := away(t)
	held := fmt.Errorf("%w: %w", ErrSingleHopHeld, mailbox.ErrRefused)
	m.set(func() { m.refuse[1], m.refuse[2] = held, held })
	id := w.send(a, b, "held")
	w.later(a, 0)
	if st, why, _ := a.svc.Detail(id); st != StateWaiting || why == whyFull {
		t.Fatalf("%v %q", st, why)
	}
}
