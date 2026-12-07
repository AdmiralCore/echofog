package chat

import (
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// introDir is the directory of a test that also takes introductions: offer is what one changes.
type introDir struct {
	Directory
	offer func()
}

func (d introDir) Offer([32]byte, *chatpb.Intro) error { d.offer(); return nil }

// A new address of the recipient makes what waits for it due at once, but not more often than once
// in wakeEvery for one account.
func TestANewAddressOfTheRecipientWakesTheLetterAtOnce(t *testing.T) {
	w, a, b, m := away(t)
	m.unknown(1, 2)
	id := w.send(a, b, "moved")
	w.later(a, 0)
	stale(t, a, id, "at the unknown queue")

	next := queue(3)
	a.svc.cfg.Dir = introDir{a.svc.cfg.Dir, func() { m.set(func() { m.book.Private = []MailTarget{next} }) }}
	a.svc.introduce(b.self.Node, &chatpb.Intro{})
	w.later(a, 0)
	if status(a, id) != StateMailbox || len(m.at(3)) != 1 {
		t.Fatalf("with the new address: %v, %d deposits", status(a, id), len(m.at(3)))
	}

	m.unknown(1, 2)
	second := w.send(a, b, "moved again")
	m.set(func() { m.book.Private = []MailTarget{queue(2)} })
	w.later(a, 0)
	next = queue(4)
	a.svc.introduce(b.self.Node, &chatpb.Intro{}) // inside wakeEvery of the last: the timer's turn
	w.later(a, 0)
	if len(m.at(4)) != 0 {
		t.Fatal("woken twice inside wakeEvery")
	}
	w.later(a, time.Minute+wakeEvery)
	if status(a, second) != StateMailbox {
		t.Fatalf("the timer did not take it: %v", status(a, second))
	}
}
