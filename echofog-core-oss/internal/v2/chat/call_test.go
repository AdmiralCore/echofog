package chat

import (
	"context"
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
