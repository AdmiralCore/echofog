package chat

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// The classes of services.md 4.2.3, written out so that a change of the code is seen here.
var lengthClasses = []int{480, 1248, 4320, 16608, 57568}

// innerLen is the length of what the box of an envelope holds.
func innerLen(t *testing.T, env []byte) int {
	t.Helper()
	m, err := chatpb.ParseSealedEnvelope(env)
	if err != nil {
		t.Fatal(err)
	}
	return len(m.GetBox()) - chatpb.BoxTag
}

func TestEveryLetterToAContactHasTheLengthOfAClass(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	for _, s := range []string{"да", "да", strings.Repeat("x", 600), strings.Repeat("x", 3000), strings.Repeat("x", 10000)} {
		w.send(a, b, s)
		w.tick(a)
	}
	w.down[b.self.Node] = true // through the mailbox: it is confirmed with a letter
	w.send(a, b, "ещё")
	w.tick(a)
	w.drain(b)
	w.tick(b)
	var got []int
	for _, e := range w.sent {
		n := innerLen(t, e.env)
		if !slices.Contains(lengthClasses, n) {
			t.Errorf("a letter holds %d bytes", n)
		}
		got = append(got, n)
	}
	if len(got) < 7 || got[1] != 480 {
		t.Fatalf("lengths %v: a short letter of a session holds 480 bytes", got)
	}
	if last := got[len(got)-1]; last != 480 {
		t.Errorf("a receipt holds %d bytes, a short letter 480", last)
	}
}

func TestLettersToAMemberHaveTheLengthOfAClassFrom1248(t *testing.T) {
	p := newMemberPair(t)
	for _, size := range []int{1, 900, 5000, 20000, 40000} {
		m := &chatpb.PersonalMessageProto{ConvEvent: make([]byte, size)}
		plain, err := memberPlain(m)
		if err != nil {
			t.Fatal(err)
		}
		if size > 16384 && len(plain) != chatpb.MaxLetterContent {
			t.Errorf("content of %d bytes pads to %d", size, len(plain))
		}
		env, err := SealMember(p.self, p.to, plain, p.now)
		if err != nil {
			t.Fatal(err)
		}
		if n := innerLen(t, env); n < 1248 || !slices.Contains(lengthClasses, n) {
			t.Errorf("a letter with %d bytes of an event holds %d", size, n)
		}
		if mine, ack := p.inbox.Take(context.Background(), env); !mine || !ack {
			t.Fatalf("the padded letter was not taken (%v %v)", mine, ack)
		}
	}
	if len(p.sink.got) != 5 {
		t.Fatalf("taken %d of 5", len(p.sink.got))
	}
}

// Receipts do not leave at the moment a letter comes: they wait and go together.
func TestDeliveryReceiptsWaitAndGoTogether(t *testing.T) {
	w := newWorld(t)
	w.tune = func(c *ServiceConfig) { c.ReceiptDelay = func() time.Duration { return 2 * time.Second } }
	a, b := w.newPeer(), w.newPeer()
	w.send(a, b, "before") // a session
	w.tick(a)
	w.down[b.self.Node] = true
	one, two := w.send(a, b, "one"), w.send(a, b, "two")
	w.tick(a)
	w.drain(b)
	before := len(w.sent)
	w.tick(b)
	if n := len(w.sent) - before; n != 0 {
		t.Fatalf("%d letters left at once", n)
	}
	w.clock.Add(2 * time.Second)
	w.tick(b)
	if n := len(w.sent) - before; n != 1 {
		t.Fatalf("%d letters carry the receipts of two", n)
	}
	for _, id := range [][16]byte{one, two} {
		if st, _ := a.svc.Status(id); st != StateDelivered {
			t.Errorf("status %v", st)
		}
	}
}
