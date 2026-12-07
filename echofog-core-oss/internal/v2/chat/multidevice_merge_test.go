package chat

import (
	"testing"
	"time"
)

// Both ways to several devices at once: the letter goes to every device of the recipient, the copy of
// the own account to the other own device, and neither to a device of the other account.
func TestTheLetterIsFannedOutBesideTheCopiesOfTheOwnAccount(t *testing.T) {
	w := newWorld(t)
	a, b1 := w.newPeer(), w.newPeer()
	a2 := w.newSibling(a)
	b2 := w.secondDevice(b1)
	w.send(a, b1, "to every device of yours")
	if n := a.svc.SendOwn(ownCopy("to my other device"), time.Hour); n != 1 {
		t.Fatalf("%d own devices queued, want 1", n)
	}
	for range 4 {
		w.later(a, 10*time.Second)
	}
	for name, d := range map[string]struct {
		p    *peer
		want string
	}{"b1": {b1, "to every device of yours"}, "b2": {b2, "to every device of yours"}, "a2": {a2, "to my other device"}} {
		if got := d.p.texts(); len(got) != 1 || got[0] != d.want {
			t.Errorf("%s got %v", name, got)
		}
	}
}
