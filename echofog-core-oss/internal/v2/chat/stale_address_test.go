package chat

import (
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// A queue no relay knows makes the address stale at once; the request for the current one is a
// separate thing, with a limit of its own.

// told is the last state of a letter that p told outside.
func told(p *peer, id [16]byte) State {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	return p.status[id]
}

// unknown makes the relay forget the queues.
func (m *anchors) unknown(queues ...byte) {
	m.set(func() {
		for _, q := range queues {
			m.refuse[q] = ErrNoQueue
		}
	})
}

// stale fails unless the letter is shown and was told as having a stale address.
func stale(t *testing.T, p *peer, id [16]byte, when string) {
	t.Helper()
	if st, why, _ := p.svc.Detail(id); st != StateStale || why != whyStale || told(p, id) != StateStale {
		t.Fatalf("%s: state %v, told %v, reason %q, want stale", when, st, told(p, id), why)
	}
}

func TestAnUnknownQueueAfterANewAddressIsStaleAgainAndAskedAgain(t *testing.T) {
	w, a, b, m := away(t)
	m.unknown(1, 2)
	first := w.send(a, b, "moved")
	w.later(a, 0)
	stale(t, a, first, "at the first unknown queue")
	w.later(a, time.Minute)
	if n := len(m.at(9)); n != 1 {
		t.Fatalf("%d requests for the address, want 1", n)
	}
	// the new address comes: the letter leaves for it by itself
	m.set(func() { m.book.Private = []MailTarget{queue(3)} })
	w.later(a, 5*time.Minute)
	if st := status(a, first); st != StateMailbox || told(a, first) != StateMailbox || len(m.at(3)) != 1 {
		t.Fatalf("with the new address: %v, told %v, %d deposits", st, told(a, first), len(m.at(3)))
	}
	// that one goes too, a few minutes after the first request
	m.unknown(3)
	second := w.send(a, b, "moved again")
	w.later(a, 0)
	stale(t, a, second, "at the second unknown queue")
	w.later(a, time.Minute)
	if n := len(m.at(9)); n != 2 {
		t.Fatalf("%d requests for the address, want 2", n)
	}
}

func TestALetterOfTheContactLetsItsAddressBeAskedAgain(t *testing.T) {
	w, a, b, m := away(t)
	m.unknown(1, 2)
	w.send(a, b, "one")
	w.later(a, 0)
	w.later(a, time.Minute)
	id := w.send(a, b, "two")
	w.later(a, 0)
	stale(t, a, id, "while the address is asked for")
	w.later(a, time.Minute)
	if n := len(m.at(9)); n != 1 {
		t.Fatalf("%d requests with nothing heard since, want 1", n)
	}
	if err := a.svc.dispatch(b.self.Node, b.self.Device, [16]byte{1}, &chatpb.PersonalMessageProto{Text: "here"}, 0, [32]byte{}); err != nil {
		t.Fatal(err)
	}
	w.later(a, time.Minute)
	w.later(a, time.Minute)
	if n := len(m.at(9)); n != 2 {
		t.Fatalf("%d requests after a letter of the contact, want 2", n)
	}
}

func TestAnAddressIsAskedOnceInTenMinutesAndTwentyTimesADay(t *testing.T) {
	w, a, b, m := away(t)
	m.unknown(1, 2)
	w.send(a, b, "silence")
	w.later(a, 0)
	for range 9 {
		w.later(a, time.Minute)
	}
	if n := len(m.at(9)); n != 1 {
		t.Fatalf("%d requests within ten minutes, want 1", n)
	}
	w.later(a, 2*time.Minute)
	w.later(a, time.Minute)
	if n := len(m.at(9)); n != 2 {
		t.Fatalf("%d requests after ten minutes, want 2", n)
	}
	for range 30 {
		w.later(a, 11*time.Minute)
		w.later(a, time.Minute)
	}
	if n := len(m.at(9)); n != 20 {
		t.Fatalf("%d requests within a day, want 20", n)
	}
	// a letter of the contact does not lift the limit of the day
	if err := a.svc.dispatch(b.self.Node, b.self.Device, [16]byte{1}, &chatpb.PersonalMessageProto{Text: "here"}, 0, [32]byte{}); err != nil {
		t.Fatal(err)
	}
	w.later(a, 11*time.Minute)
	w.later(a, time.Minute)
	if n := len(m.at(9)); n != 20 {
		t.Fatalf("%d requests within a day after a letter, want 20", n)
	}
	w.later(a, 25*time.Hour)
	w.later(a, time.Minute)
	if n := len(m.at(9)); n <= 20 {
		t.Fatalf("%d requests on the next day, want more than 20", n)
	}
}
