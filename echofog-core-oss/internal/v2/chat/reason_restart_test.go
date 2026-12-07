package chat

import (
	"context"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// A reason a letter waits for outlasts a restart, and what lifts it still delivers the letter.
// The full mailbox has its own test beside the others of it.

func TestAStaleLetterGoesToTheNewAddressAfterARestart(t *testing.T) {
	w, a, b, m := away(t)
	m.unknown(1, 2)
	id := w.send(a, b, "moved")
	w.later(a, 0)
	stale(t, a, id, "at the unknown queue")
	a.restart0(w, m)
	if st, why, ok := a.svc.Detail(id); !ok || st != StateStale || why != whyStale {
		t.Fatalf("after a restart: %v %q %v", st, why, ok)
	}
	m.set(func() { m.book.Private = []MailTarget{queue(3)} })
	w.later(a, 10*time.Minute)
	if status(a, id) != StateMailbox || len(m.at(3)) != 1 {
		t.Fatalf("with the new address: %v, %d deposits", status(a, id), len(m.at(3)))
	}
	if b.svc.Receive(context.Background(), m.at(3)[0]) != chatpb.StatusOK || len(b.texts()) != 1 {
		t.Fatalf("b got %v", b.texts())
	}
}

func TestALetterWithNoWayGoesOnTheFirstWayAfterARestart(t *testing.T) {
	w, a, b, m := away(t)
	m.set(func() { m.refuse[1], m.refuse[2] = ErrNotConnected, ErrNotConnected })
	id := w.send(a, b, "no way")
	w.later(a, 0)
	a.restart0(w, m)
	if status(a, id) != StateWaiting {
		t.Fatalf("after a restart: %v", status(a, id))
	}
	delete(w.down, b.self.Device)
	a.svc.RetryNow(&b.self.Node)
	w.later(a, 0)
	w.later(a, time.Second)
	if status(a, id) != StateDelivered || len(b.texts()) != 1 {
		t.Fatalf("with a way: %v, b got %v", status(a, id), b.texts())
	}
}
