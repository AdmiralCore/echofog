package chat

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// A first letter too long to carry the introduction is preceded by a letter of its own that carries
// it; both arrive through the mailbox and both are confirmed.
func TestALongFirstLetterIsPrecededByTheIntroduction(t *testing.T) {
	t.Run("alone", func(t *testing.T) { longFirstLetter(t, false) })
	// a pass takes the letters of people ahead of the news of a space, each with its introduction before it
	t.Run("with news of a space due", func(t *testing.T) { longFirstLetter(t, true) })
}

func longFirstLetter(t *testing.T, news bool) {
	e := newKenv(t)
	var b *peer
	var own *chatpb.Intro
	base := e.w.tune
	e.w.tune = func(sc *ServiceConfig) {
		base(sc)
		self := sc.Self.Node
		sc.Intro = func() *chatpb.Intro {
			if b == nil || self != b.self.Node {
				return nil
			}
			return own
		}
	}
	a := e.w.newPeer()
	b = e.w.newPeer()
	own = introOf(t, b, 1)
	e.know(b, a)
	if !e.dirFor(b.self.Node).keep(a.self.Node, a.prekeys(), a.prekeys().Env.Raw, true) {
		t.Fatal("b does not keep the prekeys of a")
	}
	e.dhtDown, e.direct = true, false
	e.w.mu.Lock()
	e.w.down[a.self.Device] = true
	e.w.down[b.self.Device] = true
	e.w.mu.Unlock()
	long := strings.Repeat("x", chatpb.MaxIntroBucket+1000)
	id := e.w.send(b, a, long)
	want := 2
	if news {
		if _, err := b.svc.SendSpace(context.Background(), a.self.Node, &chatpb.PersonalMessageProto{Timestamp: 1_800_000_000, ConvEvent: []byte("news")}); err != nil {
			t.Fatal(err)
		}
		want = 3
	}
	mailOf := func(p *peer) [][]byte {
		e.w.mu.Lock()
		defer e.w.mu.Unlock()
		return append([][]byte(nil), e.w.mail[p.self.Node]...)
	}
	eventually(t, "the letters are in the mailbox", func() bool {
		e.w.pass(b, 5*time.Second)
		e.w.clock.Add(time.Second)
		return len(mailOf(a)) >= want
	})
	for i, env := range mailOf(a)[:want] {
		if code, _ := a.svc.receive(context.Background(), env, 0); code != chatpb.StatusOK {
			t.Fatalf("letter %d: status %d", i, code)
		}
	}
	// the news carries no text
	if got := slices.DeleteFunc(a.texts(), func(s string) bool { return s == "" }); len(got) != 1 || got[0] != long {
		t.Fatalf("%d texts", len(got))
	}
	if _, ok := e.dirFor(a.self.Node).Introduced(b.self.Node); !ok {
		t.Fatal("the introduction did not come")
	}
	seen := 0
	eventually(t, "both letters of b are confirmed", func() bool {
		e.w.pass(a, 5*time.Second)
		e.w.clock.Add(time.Second)
		for _, env := range mailOf(b)[seen:] {
			b.svc.receive(context.Background(), env, 0)
			seen++
		}
		open := 0
		b.svc.mu.Lock()
		for _, it := range b.svc.items {
			if it.active() && !it.Receipt {
				open++
			}
		}
		b.svc.mu.Unlock()
		return open == 0 && status(b, id) == StateDelivered
	})
}

// A letter that names another version of the card of its sender makes the receiver ask for the
// address again through the recovery queue; a request is answered with the introduction.
func TestAnotherCardHashAsksForTheAddressAndARequestIsAnswered(t *testing.T) {
	e := newKenv(t)
	m := &anchors{mailFake: mailFake{w: e.w}, refuse: map[byte]error{}, put: map[byte][][]byte{},
		book: PeerAddresses{Recovery: []MailTarget{queue(9)}}}
	var a *peer
	var own *chatpb.Intro
	base := e.w.tune
	e.w.tune = func(sc *ServiceConfig) {
		base(sc)
		self := sc.Self.Node
		sc.Mail, sc.Addresses = m, m
		sc.Intro = func() *chatpb.Intro {
			if a == nil || self != a.self.Node {
				return nil
			}
			return own
		}
	}
	a = e.w.newPeer()
	b := e.w.newPeer()
	own = introOf(t, a, 1)
	e.dhtDown, e.direct = true, false
	e.w.mu.Lock()
	e.w.down[b.self.Device] = true
	e.w.mu.Unlock()
	if err := e.dirFor(a.self.Node).Offer(b.self.Node, introOf(t, b, 1)); err != nil {
		t.Fatal(err)
	}
	got, _ := e.dirFor(a.self.Node).Introduced(b.self.Node)
	letter := func(hash []byte) {
		t.Helper()
		if err := a.svc.dispatch(b.self.Node, b.self.Device, [16]byte{1}, &chatpb.PersonalMessageProto{Text: "hi", CardHash: hash}, 0, [32]byte{}); err != nil {
			t.Fatal(err)
		}
		e.w.pass(a, 5*time.Second)
		a.svc.Wait()
	}
	letter(got.Hash)
	if n := len(m.at(9)); n != 0 {
		t.Fatalf("%d requests for the card we have", n)
	}
	letter([]byte{1, 2, 3, 4, 5, 6, 7, 8})
	eventually(t, "the address is asked for", func() bool { return len(m.at(9)) == 1 })

	carried := func() int {
		a.svc.mu.Lock()
		defer a.svc.mu.Unlock()
		n := 0
		for _, it := range a.svc.items {
			if it.Carry {
				n++
			}
		}
		return n
	}
	req := &chatpb.PersonalMessageProto{Control: &chatpb.Control{Kind: &chatpb.Control_AddressRequest{AddressRequest: &chatpb.AddressRequest{Nonce: make([]byte, 16)}}}}
	for i := range 3 {
		if err := a.svc.dispatch(b.self.Node, b.self.Device, [16]byte{2, byte(i)}, req, 0, [32]byte{}); err != nil {
			t.Fatal(err)
		}
	}
	if carried() != 1 {
		t.Fatalf("%d letters carry the introduction in answer", carried())
	}
}
