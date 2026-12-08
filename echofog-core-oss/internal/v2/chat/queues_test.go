package chat

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// A letter lies in the recipient's queues from the start: on the first anchor at once, on the second
// when no receipt came in time, and the same bytes again once a day.

// anchors is the mailbox of a node that deposits into named queues, and its address book.
type anchors struct {
	mailFake
	mu      sync.Mutex
	book    PeerAddresses
	refuse  map[byte]error // by the first byte of the queue
	put     map[byte][][]byte
	reached int
	tried   map[byte]int
}

func queue(b byte) MailTarget {
	return MailTarget{Relay: [32]byte{b}, Queue: [16]byte{b}, NotAfter: time.Unix(1_900_000_000, 0)}
}

func (m *anchors) DepositTo(_ context.Context, t MailTarget, env []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tried == nil {
		m.tried = map[byte]int{}
	}
	m.tried[t.Queue[0]]++
	if err := m.refuse[t.Queue[0]]; err != nil {
		return err
	}
	m.put[t.Queue[0]] = append(m.put[t.Queue[0]], env)
	return nil
}

func (m *anchors) Addresses([32]byte) PeerAddresses {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.book
}

func (m *anchors) Reach(context.Context, [32]byte) { m.mu.Lock(); m.reached++; m.mu.Unlock() }

func (m *anchors) at(q byte) [][]byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.put[q]
}

func (m *anchors) set(f func()) { m.mu.Lock(); f(); m.mu.Unlock() }

// away makes a, who deposits into the queues 1 and 2 of b and the recovery queue 9, and b, who
// cannot be reached directly.
func away(t *testing.T) (w *world, a, b *peer, m *anchors) {
	t.Helper()
	w = newWorld(t)
	m = &anchors{mailFake: mailFake{w: w}, refuse: map[byte]error{}, put: map[byte][][]byte{},
		book: PeerAddresses{Private: []MailTarget{queue(1), queue(2)}, Recovery: []MailTarget{queue(9)}}}
	w.tune = func(sc *ServiceConfig) { sc.Mail, sc.Addresses, sc.Reach = m, m, m }
	a = w.newPeer()
	w.tune = nil
	b = w.newPeer()
	w.down[b.self.Device] = true
	return w, a, b, m
}

// later moves the clock and runs one pass of p.
func (w *world) later(p *peer, d time.Duration) {
	w.t.Helper()
	w.clock.Add(d)
	w.tick(p)
	p.svc.Wait()
}

func TestTheSecondAnchorGetsTheSameBytesAfter45Seconds(t *testing.T) {
	w, a, b, m := away(t)
	id := w.send(a, b, "two anchors")
	w.later(a, 0)
	if status(a, id) != StateMailbox || len(m.at(1)) != 1 || len(m.at(2)) != 0 {
		t.Fatalf("at once: %v, %d and %d", status(a, id), len(m.at(1)), len(m.at(2)))
	}
	w.later(a, 44*time.Second)
	if len(m.at(2)) != 0 {
		t.Fatal("the second anchor before 45 s")
	}
	w.later(a, time.Second)
	if len(m.at(1)) != 1 || len(m.at(2)) != 1 || !bytes.Equal(m.at(1)[0], m.at(2)[0]) {
		t.Fatalf("after 45 s: %d and %d", len(m.at(1)), len(m.at(2)))
	}
	if b.svc.Receive(context.Background(), m.at(2)[0]) != chatpb.StatusOK {
		t.Fatal("the copy does not open")
	}
}

func TestTheSameBytesAreDepositedOnceADayUntilTheReceipt(t *testing.T) {
	w, a, b, m := away(t)
	id := w.send(a, b, "daily")
	w.later(a, 0)
	first := m.at(1)[0]
	w.later(a, time.Minute)
	a.restart0(w, m)
	for range 5 {
		w.later(a, time.Hour)
	}
	if len(m.at(1)) != 1 {
		t.Fatalf("%d deposits within a day", len(m.at(1)))
	}
	w.later(a, 19*time.Hour)
	w.later(a, time.Minute)
	if got := m.at(1); len(got) != 2 || !bytes.Equal(got[1], first) {
		t.Fatalf("after a day: %d deposits", len(got))
	}
	for _, e := range m.at(2) {
		if !bytes.Equal(e, first) {
			t.Fatal("another envelope on the second anchor")
		}
	}
	a.svc.mu.Lock()
	it := a.svc.items[id]
	a.svc.mu.Unlock()
	a.svc.set(it, StateDelivered, time.Time{})
	n := len(m.at(1))
	w.later(a, 25*time.Hour)
	if len(m.at(1)) != n {
		t.Fatal("deposited after the receipt")
	}
}

// restart0 restarts a peer with the same mailbox.
func (p *peer) restart0(w *world, m *anchors) {
	w.tune = func(sc *ServiceConfig) { sc.Mail, sc.Addresses, sc.Reach = m, m, m }
	p.restart()
	w.tune = nil
}

func TestAFullQueueIsWaitedForAndTheAddressStands(t *testing.T) {
	w, a, b, m := away(t)
	m.set(func() { m.refuse[1], m.refuse[2] = ErrQueueFull, ErrQueueFull })
	id := w.send(a, b, "no room")
	w.later(a, 0)
	st, why, _ := a.svc.Detail(id)
	if st != StateStale || !strings.Contains(why, "unavailable") {
		t.Fatalf("%v %q", st, why)
	}
	w.later(a, 2*time.Minute)
	if len(m.at(9)) != 0 || m.reached != 0 {
		t.Fatal("a full queue was taken for a lost address")
	}
	m.set(func() { delete(m.refuse, 1) })
	w.later(a, 2*time.Minute)
	if status(a, id) != StateMailbox || len(m.at(1)) != 1 {
		t.Fatalf("with room again: %v", status(a, id))
	}
}

func TestAnUnknownQueueAsksTheRecoveryQueueAndThenTheSpaces(t *testing.T) {
	w, a, b, m := away(t)
	m.set(func() { m.refuse[1], m.refuse[2] = ErrNoQueue, ErrNoQueue })
	id := w.send(a, b, "moved")
	w.later(a, 0)
	w.later(a, time.Minute)
	if got := m.at(9); len(got) != 1 {
		t.Fatalf("%d letters in the recovery queue, want the one request", len(got))
	}
	if b.svc.Receive(context.Background(), m.at(9)[0]) != chatpb.StatusOK {
		t.Fatal("the request does not open")
	}
	if len(b.ctrl) != 1 || b.ctrl[0].GetAddressRequest() == nil {
		t.Fatalf("b was asked %v", b.ctrl)
	}
	if m.reached != 0 || status(a, id) != StateStale {
		t.Fatalf("before the answer to the request: %v, spaces asked %d times, want stale and none", status(a, id), m.reached)
	}
	// the recovery queue is gone too: the spaces are asked, and the address stays stale
	m.set(func() { m.refuse[9] = ErrNoQueue })
	w.later(a, 25*time.Hour)
	w.later(a, time.Minute)
	if st, why, _ := a.svc.Detail(id); st != StateStale || why == "" || m.reached == 0 {
		t.Fatalf("%v %q, spaces asked %d times", st, why, m.reached)
	}
	// a new address is learnt: the letter goes there, the same envelope
	m.set(func() { m.book = PeerAddresses{Private: []MailTarget{queue(3)}} })
	w.later(a, 2*time.Minute)
	if status(a, id) != StateMailbox || len(m.at(3)) != 1 {
		t.Fatalf("after the new address: %v, %d", status(a, id), len(m.at(3)))
	}
}

func TestALetterOverAHealthySessionLiesInTheMailboxToo(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	a.svc.hedge = 5 * time.Second
	id := w.send(a, b, "both ways")
	w.pass(a, 5*time.Second)
	a.svc.Wait()
	if status(a, id) != StateDelivered {
		t.Fatalf("%v", status(a, id))
	}
	if n := w.deposits(b); n != 1 {
		t.Fatalf("%d deposits, want 1", n)
	}
}
