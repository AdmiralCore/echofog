package chat

import (
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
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

// An item written to one device alone is never fanned out to another. SendOwn takes only wires, which the
// fan-out leaves alone for that reason too, so the item here is a plain letter: nothing but Only holds it.
func TestAnItemForOneDeviceIsNotFannedOutToAnother(t *testing.T) {
	w := newWorld(t)
	a := w.newPeer()
	b := w.newSibling(a)
	c := w.newSibling(a)
	m := &chatpb.PersonalMessageProto{Text: "for b alone", Timestamp: 1_800_000_000}
	if _, err := a.svc.putTo(a.self.Node, b.self.Device, time.Hour, m, false, false, false); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		w.later(a, 10*time.Second)
	}
	if got := b.texts(); len(got) != 1 || got[0] != "for b alone" {
		t.Fatalf("b got %v", got)
	}
	if got := c.texts(); len(got) != 0 {
		t.Fatalf("c got %v", got)
	}
}
