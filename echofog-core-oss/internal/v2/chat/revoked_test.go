package chat

import (
	"context"
	"testing"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// A removed device keeps its ratchet with the others: what it writes after the list says it is removed is not taken,
// so nothing is answered to it. The devices that stay write as before.
func TestAMemberTakesNothingFromARemovedDevice(t *testing.T) {
	w := newWorld(t)
	var removed [32]byte
	w.tune = func(sc *ServiceConfig) {
		sc.Revoked = func(_, device [32]byte, _ uint64) bool { return device == removed }
	}
	a, c := w.newPeer(), w.newPeer()
	b := w.newSibling(a)
	w.send(b, c, "before")
	w.tick(b)
	if got := c.texts(); len(got) != 1 {
		t.Fatalf("before the removal: %v", got)
	}
	removed = b.self.Device
	w.send(b, c, "after")
	w.tick(b)
	w.send(a, c, "mine")
	w.tick(a)
	if got := c.texts(); len(got) != 2 || got[1] != "mine" {
		t.Fatalf("after the removal: %v", got)
	}
}

func TestAMemberLetterOfARemovedDeviceIsNotTaken(t *testing.T) {
	p := newMemberPair(t)
	p.inbox.Revoked = func(_, device [32]byte, carried uint64) bool { return device != [32]byte{} && carried == 1 }
	env := p.letter(t, &chatpb.PersonalMessageProto{ConvSync: []byte("ask")})
	if mine, ack := p.inbox.Take(context.Background(), env); !mine || !ack || len(p.sink.got) != 0 {
		t.Fatalf("mine %v ack %v, handed over %d", mine, ack, len(p.sink.got))
	}
}
