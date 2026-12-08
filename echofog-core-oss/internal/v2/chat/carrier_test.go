package chat

import (
	"context"
	"testing"
)

// A carrier says how a parcel ended and leaves the letter as it was.
func TestACarrierLeavesTheStateOfTheLetter(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	id := w.send(a, b, "wait here")
	before := status(a, id)
	a.svc.mu.Lock()
	it := a.svc.items[id]
	var kept State
	if it != nil {
		kept = it.State
	}
	a.svc.mu.Unlock()
	if it == nil {
		t.Fatal("no letter")
	}
	p := &Parcel{ID: id, Account: b.self.Node, Device: b.self.Device, Envelope: []byte("sealed"), it: it}
	for _, c := range []struct {
		Carrier
		kind ResultKind
	}{{callCarrier{a.svc}, Answered}, {mailboxCarrier{a.svc}, Held}} {
		r, err := c.Send(context.Background(), p)
		if err != nil || r.Kind != c.kind {
			t.Errorf("%s: %+v, %v", c.Name(), r, err)
		}
		a.svc.mu.Lock()
		state := it.State
		a.svc.mu.Unlock()
		if state != kept || status(a, id) != before {
			t.Errorf("%s: the letter became %v", c.Name(), status(a, id))
		}
	}
}

// Why no anchor took a letter is what the anchors said, not what the carrier says of its own failure.
func TestTheReasonOfARefusalByTheQueuesStays(t *testing.T) {
	w, a, b, m := away(t)
	m.set(func() { m.refuse[1], m.refuse[2] = ErrNotConnected, ErrNotConnected })
	id := w.send(a, b, "why")
	w.later(a, 0)
	if st, why, _ := a.svc.Detail(id); st != StateWaiting || why != ErrNotConnected.Error() {
		t.Fatalf("%v %q", st, why)
	}
}
