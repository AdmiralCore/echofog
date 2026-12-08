package chat

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// What a refusal does to the envelope: a letter of a person and a page are sealed anew, what the node says of itself and
// of a call goes again as it was.
func TestARefusedServiceMessageKeepsItsEnvelope(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	control := func(c *chatpb.Control) *chatpb.PersonalMessageProto { return &chatpb.PersonalMessageProto{Control: c} }
	ids := &chatpb.Receipt{Ids: [][]byte{make([]byte, 16)}}
	for _, c := range []struct {
		name     string
		m        *chatpb.PersonalMessageProto
		recovery bool
		anew     bool
	}{
		{name: "a letter", m: &chatpb.PersonalMessageProto{Text: "text"}, anew: true},
		{name: "a page", m: &chatpb.PersonalMessageProto{ConvSync: []byte("page")}, anew: true},
		{name: "a reset", m: control(&chatpb.Control{Kind: &chatpb.Control_Reset_{Reset_: &chatpb.Reset{}}})},
		{name: "a delivery receipt", m: control(&chatpb.Control{Kind: &chatpb.Control_Delivered{Delivered: ids}})},
		{name: "a read receipt", m: control(&chatpb.Control{Kind: &chatpb.Control_Read{Read: ids}})},
		{name: "a request for an address", m: addressRequest(), recovery: true},
		{name: "a call", m: &chatpb.PersonalMessageProto{Call: &chatpb.CallSignal{CallId: "c"}}},
	} {
		id, err := a.svc.put(b.self.Node, c.m, false, c.recovery, false)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		env := []byte("sealed: " + c.name)
		a.svc.mu.Lock()
		it := a.svc.items[id]
		it.Env, it.Device, it.Init = bytes.Clone(env), b.self.Device, false
		a.svc.mu.Unlock()
		a.svc.answered(it, b.self.Device, env, chatpb.StatusRefused)
		after, _ := envOf(a, id)
		if c.anew && after != nil {
			t.Errorf("%s kept its envelope", c.name)
		}
		if !c.anew && !bytes.Equal(after, env) {
			t.Errorf("%s was sealed anew", c.name)
		}
	}
}

// Every new envelope takes a key, and the other end follows a chain only so far (x3dh.MaxSkip). A hundred letters that
// are all refused as often as they are sealed anew stay within it: all of them open once the other end takes them.
func TestAHundredRefusedLettersStayWithinTheReachOfTheChain(t *testing.T) {
	const letters = 100
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	w.mailDown = true
	refused := chatpb.StatusRefused
	set := func(v *uint32) { l.mu.Lock(); l.answer = v; l.mu.Unlock() }
	set(&refused)
	// a pass over a hundred letters takes longer than the helpers of the other tests allow
	pass := func() {
		w.clock.Add(time.Hour)
		w.pass(a, 2*time.Minute)
		a.svc.Wait()
	}
	var ids [][16]byte
	for i := range letters {
		ids = append(ids, w.send(a, b, fmt.Sprint("letter ", i)))
	}
	reseals := func() (n int) {
		a.svc.mu.Lock()
		defer a.svc.mu.Unlock()
		for _, id := range ids {
			if it := a.svc.items[id]; it != nil {
				n += it.Resealed
			}
		}
		return n
	}
	for i := 0; i < 40 && reseals() < letters*maxReseals; i++ {
		pass()
	}
	if n := reseals(); n != letters*maxReseals {
		t.Fatalf("%d envelopes made anew, want %d", n, letters*maxReseals)
	}
	set(nil)
	for range 5 {
		pass()
	}
	lost := 0
	for i, id := range ids {
		if status(a, id) != StateDelivered || times(b, fmt.Sprint("letter ", i)) != 1 {
			lost++
		}
	}
	if lost != 0 {
		t.Fatalf("%d of %d letters never opened", lost, letters)
	}
}
