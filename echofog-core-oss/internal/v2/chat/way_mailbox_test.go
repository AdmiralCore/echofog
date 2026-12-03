package chat

import (
	"testing"
	"time"
)

// A letter that went to the mailbox because there was no session does not wait for the ten seconds
// of its call when a way to the contact appears: the contact that returned to the network is written
// to at once (NETWORK-RETURN, the letter to a returned client).
func TestAWayToTheContactMakesTheLetterInTheMailboxDueAtOnce(t *testing.T) {
	w, a, b, l := racing(t)
	id := w.send(a, b, "to the box")
	w.pass(a, 5*time.Second)
	if st := status(a, id); st != StateMailbox {
		t.Fatalf("status %v, want in the mailbox", st)
	}
	l.mu.Lock()
	l.open[b.self.Device] = true // the contact came back: a session with it
	l.mu.Unlock()
	w.clock.Add(time.Second) // far from the ten seconds of the call
	a.svc.RetryNow(&b.self.Node)
	w.pass(a, 5*time.Second)
	eventually(t, "the letter reaches the contact that came back", func() bool { return status(a, id) == StateDelivered })
}
