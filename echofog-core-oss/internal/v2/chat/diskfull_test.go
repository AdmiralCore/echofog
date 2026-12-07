package chat

import (
	"context"
	"testing"
)

// A letter that cannot be written down stays with the anchor and is taken once there is room.
func TestDiskFullLetterIsNotAcknowledged(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	w.down[b.self.Device] = true
	w.send(a, b, "waits for room")
	w.tick(a)
	if len(w.mail[b.self.Node]) != 1 {
		t.Fatal("nothing was deposited")
	}
	env := w.mail[b.self.Node][0]
	b.full.Store(true)
	for i := 0; i < 3; i++ {
		if b.svc.ReceiveItem(context.Background(), env) {
			t.Fatal("acknowledged on a full disk")
		}
	}
	if len(b.inbox) != 0 {
		t.Fatalf("shown without being kept: %v", b.texts())
	}
	b.full.Store(false)
	if !b.svc.ReceiveItem(context.Background(), env) {
		t.Fatal("not taken after room appeared")
	}
	if got := b.texts(); len(got) != 1 || got[0] != "waits for room" {
		t.Fatalf("b got %v", got)
	}
}
