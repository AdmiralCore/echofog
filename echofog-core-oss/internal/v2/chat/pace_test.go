package chat

import (
	"context"
	"fmt"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// A session takes DeliverRate DELIVER frames a second and closes the rest unanswered (services.md 4.4). A sender with
// more than that to say, a space's history handed to a newcomer, keeps under the rate itself: a letter turned away
// waits for seconds while later ones move the ratchet on, and may not open when it comes at last.

func TestNoMoreLettersASecondThanASessionTakes(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	var ids [][16]byte
	for i := range 3 * DeliverRate {
		ids = append(ids, w.send(a, b, fmt.Sprintf("letter %d", i)))
	}
	before, _ := l.counts()
	w.pass(a, 10*time.Second)
	a.svc.Wait()
	after, _ := l.counts()
	if n := after - before; n == 0 || n >= DeliverRate {
		t.Fatalf("%d letters in one second, want some and under %d", n, DeliverRate)
	}
	for range 10 {
		before = after
		w.clock.Add(time.Second)
		w.pass(a, 10*time.Second)
		a.svc.Wait()
		after, _ = l.counts()
		if n := after - before; n >= DeliverRate {
			t.Fatalf("%d letters in one second, want under %d", n, DeliverRate)
		}
	}
	for i, id := range ids {
		if st := status(a, id); st != StateDelivered {
			t.Fatalf("letter %d: %v", i, st)
		}
	}
}

// What a call or a window says now does not wait behind a history.
func TestAWireWordDoesNotWaitForTheRate(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	for i := range 2 * DeliverRate {
		w.send(a, b, fmt.Sprintf("letter %d", i))
	}
	w.pass(a, 10*time.Second)
	a.svc.Wait()
	id, err := a.svc.Send(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{Timestamp: 1_800_000_000, Metadata: "now"})
	if err != nil {
		t.Fatal(err)
	}
	w.pass(a, 10*time.Second)
	a.svc.Wait()
	if st := status(a, id); st != StateDelivered {
		t.Fatalf("the wire word: %v", st)
	}
}
