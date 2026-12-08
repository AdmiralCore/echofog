package chat

import (
	"context"
	"errors"
	"testing"
	"time"
)

type testHold struct {
	got []Parcel
	err error
}

func (h *testHold) Name() string { return "test hold" }

func (h *testHold) Send(_ context.Context, p *Parcel) (Result, error) {
	h.got = append(h.got, *p)
	return Result{Kind: Held}, h.err
}

// noMail makes a and b, who cannot be reached, with the mailbox down.
func noMail(t *testing.T) (w *world, a, b *peer) {
	t.Helper()
	w = newWorld(t)
	a, b = w.newPeer(), w.newPeer()
	w.down[b.self.Device], w.mailDown = true, true
	return w, a, b
}

func TestAHoldTakesWhatTheMailboxDidNot(t *testing.T) {
	w, a, b := noMail(t)
	down, up, spare := &testHold{err: errors.New("closed")}, &testHold{}, &testHold{}
	a.svc.cfg.Holds = []Carrier{down, up, spare}
	id := w.send(a, b, "kept elsewhere")
	w.pass(a, 5*time.Second)
	if len(down.got) == 0 || len(up.got) == 0 || len(spare.got) != 0 {
		t.Fatalf("asked %d, %d, %d times", len(down.got), len(up.got), len(spare.got))
	}
	if p := up.got[0]; p.ID != id || p.Account != b.self.Node || len(p.Envelope) == 0 {
		t.Errorf("parcel %x for %x of %d bytes", p.ID, p.Account, len(p.Envelope))
	}
	if st, why, _ := a.svc.Detail(id); st != StateMailbox || why != "" {
		t.Errorf("state %v, why %q", st, why)
	}
}

func TestAHoldThatFailsLeavesWhatTheMailboxSaid(t *testing.T) {
	var why [2]string
	var st [2]State
	for i := range why {
		w, a, b := noMail(t)
		h := &testHold{err: errors.New("closed")}
		if i == 1 {
			a.svc.cfg.Holds = []Carrier{h}
		}
		id := w.send(a, b, "nowhere to go")
		w.pass(a, 5*time.Second)
		st[i], why[i], _ = a.svc.Detail(id)
		if i == 1 && len(h.got) == 0 {
			t.Fatal("the hold was not asked")
		}
	}
	if why[0] == "" || why[0] != why[1] || st[0] != st[1] {
		t.Errorf("without a hold %q %v, with a failing one %q %v", why[0], st[0], why[1], st[1])
	}
}

func TestAHoldClearsWhatTheMailboxSaidBefore(t *testing.T) {
	w, a, b := noMail(t)
	id := w.send(a, b, "refused, then held")
	w.pass(a, 5*time.Second)
	if _, why, _ := a.svc.Detail(id); why == "" {
		t.Fatal("the mailbox gave no reason")
	}
	a.svc.cfg.Holds = []Carrier{&testHold{}}
	w.later(a, 10*time.Minute)
	if st, why, _ := a.svc.Detail(id); st != StateMailbox || why != "" {
		t.Errorf("state %v, why %q", st, why)
	}
}
