package chat

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// Both ends are reached through their mailboxes only. Letters of a lie where b does not fetch for a while, and the talk
// goes on past them: when b takes them at last, the keys of the oldest envelopes are gone. The relay is told to drop
// them and a is told nothing: each must still reach b, once.
func TestLettersInAMailboxThatTheTalkOvertookStillOpen(t *testing.T) {
	t.Skip("1165: a recipient reached through a mailbox says nothing of a letter it cannot open; no fix yet")

	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	w.down[a.self.Device], w.down[b.self.Device] = true, true
	say := func(from, to *peer, text string) {
		id := w.send(from, to, text)
		w.aSecond(from)
		w.drain(to)
		w.aSecond(to) // the receipt
		w.drain(from)
		if st := status(from, id); st != StateDelivered {
			t.Fatalf("%q: %v", text, st)
		}
	}
	say(a, b, "hello")
	say(b, a, "hello back")

	// more turns with a letter left behind than a session keeps the keys of
	var late [][16]byte
	var aside [][]byte
	for i := range 8 {
		late = append(late, w.send(a, b, fmt.Sprint("late ", i)))
		w.aSecond(a)
		w.mu.Lock()
		aside = append(aside, w.mail[b.self.Node]...)
		w.mail[b.self.Node] = nil
		w.mu.Unlock()
		say(a, b, fmt.Sprint("a letter ", i))
		say(b, a, fmt.Sprint("a reply ", i))
	}
	if len(aside) != len(late) {
		t.Fatalf("%d envelopes left behind, want %d", len(aside), len(late))
	}
	for _, env := range aside {
		if !b.svc.ReceiveItem(context.Background(), env) {
			t.Fatal("the relay is told to keep it")
		}
	}

	for range 72 {
		w.clock.Add(time.Hour)
		w.aSecond(a)
		w.drain(b)
		w.aSecond(b)
		w.drain(a)
	}
	for i, id := range late {
		if n := times(b, fmt.Sprint("late ", i)); n != 1 {
			t.Errorf("late %d shown %d times", i, n)
		}
		if st := status(a, id); st != StateDelivered {
			t.Errorf("late %d: the sender still sees %v", i, st)
		}
	}
}
