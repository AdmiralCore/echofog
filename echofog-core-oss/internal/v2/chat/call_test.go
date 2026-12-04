package chat

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

func invite(id string) *chatpb.CallSignal {
	c := make([]byte, 32)
	c[0] = 7
	return &chatpb.CallSignal{CallId: id, Kind: chatpb.CallKind_CALL_KIND_INVITE, Coordinator: c}
}

// A call goes to every anchor of the account at once, and it is given up after a minute.
func TestACallLiesOnBothAnchorsAtOnceAndNotForLong(t *testing.T) {
	w, a, b, m := away(t)
	id, err := a.svc.SendCall(b.self.Node, invite("call_one"))
	if err != nil {
		t.Fatal(err)
	}
	w.later(a, 0)
	if len(m.at(1)) != 1 || len(m.at(2)) != 1 {
		t.Fatalf("at once: %d on the first anchor, %d on the second", len(m.at(1)), len(m.at(2)))
	}
	w.later(a, 61*time.Second)
	w.later(a, 25*time.Hour)
	if _, there := a.svc.Status(id); there || len(m.at(1)) != 1 || len(m.at(2)) != 1 {
		t.Fatalf("after a minute: still queued %v, %d and %d deposits", there, len(m.at(1)), len(m.at(2)))
	}
}

// A call that lies in a queue behind fifty letters is handed over first, with the time it lay down.
func TestACallBehindFiftyLettersIsHandedOverFirstWithItsAge(t *testing.T) {
	var got []Incoming
	w, a, b, m := away(t)
	w.tune = func(sc *ServiceConfig) {
		take := sc.Events.Message
		sc.Events.Message = func(in Incoming) error {
			got = append(got, in)
			return take(in)
		}
	}
	b.restart()
	for i := range 50 {
		w.send(a, b, fmt.Sprint("letter ", i))
		w.later(a, 0)
	}
	if _, err := a.svc.SendCall(b.self.Node, invite("call_two")); err != nil {
		t.Fatal(err)
	}
	w.later(a, 0)
	envs := m.at(1)
	if len(envs) != 51 {
		t.Fatalf("%d envelopes on the anchor", len(envs))
	}
	stored := make([]uint64, len(envs))
	for i := range stored {
		stored[i] = uint64(1_000_000 + i)
	}
	for i, ok := range b.svc.ReceiveFetched(context.Background(), envs, stored) {
		if !ok {
			t.Fatalf("envelope %d not taken", i)
		}
	}
	if len(got) != 51 || got[0].Message.GetCall().GetCallId() != "call_two" {
		t.Fatalf("%d handed over, the first a call: %v", len(got), len(got) > 0 && got[0].Message.GetCall() != nil)
	}
	if got[0].Stored.Unix() != 1_000_050 || got[1].Stored.Unix() != 1_000_000 {
		t.Fatalf("stored %d and %d", got[0].Stored.Unix(), got[1].Stored.Unix())
	}
}

// An invitation leaves the sender only within the 45 s of its call: whatever kept it, no way takes it
// later, a repeat made near the end included.
func TestAnInviteOlderThan45SecondsNeverLeavesTheSender(t *testing.T) {
	w, a, b, m := away(t)
	m.set(func() { m.refuse[1], m.refuse[2] = errors.New("full"), errors.New("full") })
	first, err := a.svc.SendCall(b.self.Node, invite("call_late"))
	if err != nil {
		t.Fatal(err)
	}
	w.later(a, 0)
	w.later(a, 42*time.Second)
	again, err := a.svc.SendCall(b.self.Node, invite("call_late"))
	if err != nil {
		t.Fatal(err)
	}
	w.later(a, 0)
	w.clock.Add(4 * time.Second)
	m.set(func() { clear(m.refuse) })
	w.down[b.self.Device] = false
	a.svc.RetryNow(&b.self.Node)
	a.svc.Flush(context.Background(), [][32]byte{b.self.Node})
	a.svc.Wait()
	if len(m.at(1))+len(m.at(2)) != 0 || len(b.inbox) != 0 {
		t.Fatalf("left late: %d and %d deposits, %d handed over", len(m.at(1)), len(m.at(2)), len(b.inbox))
	}
	for _, id := range [][16]byte{first, again} {
		if _, there := a.svc.Status(id); there {
			t.Fatal("still in the outbox")
		}
	}
}

// A call that was not taken and is offered again from its kept text has no stamp: it does not ring.
func TestACallOfferedAgainFromTheKeptTextHasNoStamp(t *testing.T) {
	var got []Incoming
	var refuse bool
	w := newWorld(t)
	a := w.newPeer()
	w.tune = func(sc *ServiceConfig) {
		take := sc.Events.Message
		sc.Events.Message = func(in Incoming) error {
			got = append(got, in)
			if refuse {
				return errors.New("not now")
			}
			return take(in)
		}
	}
	b := w.newPeer()
	w.tune = nil
	refuse = true
	if _, err := a.svc.SendCall(b.self.Node, invite("call_kept")); err != nil {
		t.Fatal(err)
	}
	w.tick(a)
	a.svc.Wait()
	if len(got) != 1 || got[0].Stored.IsZero() {
		t.Fatalf("over the session: %d handed over, stamped %v", len(got), len(got) > 0 && !got[0].Stored.IsZero())
	}
	refuse = false
	w.clock.Add(61 * time.Second)
	w.tick(b)
	if len(got) != 2 || !got[1].Stored.IsZero() {
		t.Fatalf("offered again: %d handed over, stamp %v", len(got), got[len(got)-1].Stored)
	}
}
