package chat

import (
	"context"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// Pages of a history are sealed when they are first tried. Letters go ahead of them while they wait for a turn, and
// every reply moves the ratchet on: the pages that go at last must still open at the other end.
func TestPagesThatLettersOvertookStillOpen(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	w.mailDown = true
	set := func(v bool) { l.mu.Lock(); l.noPages = v; l.mu.Unlock() }
	pass := func(p *peer) {
		w.clock.Add(time.Second)
		w.pass(p, 10*time.Second)
		p.svc.Wait()
	}

	set(true)
	var pages [][16]byte
	// a talk while a history comes: a page is queued, and tried, at every turn, more turns than the sessions keep the
	// keys of
	for i := range 8 {
		page, err := a.svc.Send(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{Timestamp: 1_800_000_000, ConvSync: []byte("page")})
		if err != nil {
			t.Fatal(err)
		}
		pages = append(pages, page)
		pass(a)
		a.svc.mu.Lock()
		it := a.svc.items[page]
		sealed := it != nil && len(it.Env) > 0
		a.svc.mu.Unlock()
		if !sealed {
			t.Fatalf("page %d was not tried", i)
		}
		id := w.send(a, b, "a letter")
		pass(a)
		if st := status(a, id); st != StateDelivered {
			t.Fatalf("letter %d: %v", i, st)
		}
		re := w.send(b, a, "a reply")
		pass(b)
		if st := status(b, re); st != StateDelivered {
			t.Fatalf("reply %d: %v", i, st)
		}
	}

	set(false)
	for range 20 {
		w.clock.Add(time.Minute)
		pass(a)
	}
	lost := 0
	for _, id := range pages {
		if status(a, id) != StateDelivered {
			lost++
		}
	}
	if lost != 0 {
		t.Fatalf("%d of %d pages never opened", lost, len(pages))
	}
}
