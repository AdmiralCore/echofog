package chat

import (
	"bytes"
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// A letter that an anchor of the recipient did not take is brought to it later: the other anchor may die, and the
// recipient would never see the letter.

var errAway = errors.New("away")

func (m *anchors) down(q byte, down bool) {
	m.set(func() {
		if down {
			m.refuse[q] = errAway
		} else {
			delete(m.refuse, q)
		}
	})
}

func (m *anchors) asked(q byte) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.tried[q]
}

func TestALetterTheFirstAnchorMissedIsBroughtToIt(t *testing.T) {
	w, a, b, m := away(t)
	m.down(1, true)
	id := w.send(a, b, "first anchor away")
	w.later(a, 0)
	if status(a, id) != StateMailbox || len(m.at(1)) != 0 || len(m.at(2)) != 1 {
		t.Fatalf("at once: %v, %d and %d", status(a, id), len(m.at(1)), len(m.at(2)))
	}
	a.restart0(w, m) // what is owed outlives the sender
	m.down(1, false)
	w.later(a, hintFirst+time.Second)
	if len(m.at(1)) != 1 || !bytes.Equal(m.at(1)[0], m.at(2)[0]) {
		t.Fatalf("the first anchor is back: %d letters there", len(m.at(1)))
	}
	// the second anchor dies with what it holds: the recipient reads the first, once
	if b.svc.Receive(context.Background(), m.at(1)[0]) != chatpb.StatusOK ||
		b.svc.Receive(context.Background(), m.at(2)[0]) != chatpb.StatusDuplicate {
		t.Fatal("the copies are not one letter")
	}
	for range 4 {
		w.later(a, time.Hour)
	}
	if len(m.at(1)) != 1 || len(m.at(2)) != 1 {
		t.Fatalf("deposited again: %d and %d", len(m.at(1)), len(m.at(2)))
	}
}

func TestAnAnchorThatStaysAwayIsAskedEverMoreRarely(t *testing.T) {
	w, a, b, m := away(t)
	m.down(1, true)
	w.send(a, b, "still away")
	w.later(a, 0)
	for range 120 {
		w.later(a, time.Minute)
	}
	// at once, then after 45 s, 90 s, 3, 6, 12 minutes and every 15 after
	if n := m.asked(1); n < 6 || n > 13 {
		t.Fatalf("asked %d times in two hours", n)
	}
}

func TestWhatIsOwedToAnchorsIsBounded(t *testing.T) {
	defer func(a, b int) { maxOwedPerAccount, maxOwed = a, b }(maxOwedPerAccount, maxOwed)
	maxOwedPerAccount, maxOwed = 3, 100
	w, a, b, m := away(t)
	m.down(1, true)
	var ids [][16]byte
	for range 6 {
		ids = append(ids, w.send(a, b, "many"))
		w.later(a, time.Second)
	}
	a.svc.mu.Lock()
	var owing []int
	for i, id := range ids {
		if it := a.svc.items[id]; it != nil && len(it.Owed) > 0 {
			owing = append(owing, i)
		}
	}
	a.svc.mu.Unlock()
	if len(owing) != 3 || owing[0] != 3 {
		t.Fatalf("owing: %v, want the three newest", owing)
	}
}

// The mirror case: the second anchor is away when its turn comes. It is asked again until it takes the letter.
func TestALetterTheSecondAnchorMissedIsBroughtToIt(t *testing.T) {
	w, a, b, m := away(t)
	m.down(2, true)
	w.send(a, b, "second anchor away")
	w.later(a, 0)
	w.later(a, SecondAnchorAfter)
	m.down(2, false)
	w.later(a, mailboxRetry+time.Second)
	if len(m.at(1)) != 1 || len(m.at(2)) != 1 {
		t.Fatalf("%d and %d", len(m.at(1)), len(m.at(2)))
	}
}

// slowAnchor is the mailbox whose anchor of queue (the first when not set), once hung, answers nothing until it is let
// go, as a forwarding relay that cannot reach it.
type slowAnchor struct {
	*anchors
	queue    byte
	late     bool // once let go it takes what it held, as a slow anchor that is alive
	hung     atomic.Pointer[chan struct{}]
	inflight atomic.Int32
	most     atomic.Int32
}

func (s *slowAnchor) DepositTo(ctx context.Context, t MailTarget, env []byte) error {
	if hold := s.hung.Load(); hold != nil && t.Queue[0] == max(s.queue, 1) {
		n := s.inflight.Add(1)
		defer s.inflight.Add(-1)
		if n > s.most.Load() {
			s.most.Store(n)
		}
		select {
		case <-*hold:
		case <-ctx.Done():
		}
		if !s.late {
			return errAway
		}
	}
	return s.anchors.DepositTo(ctx, t, env)
}

// What is owed to an anchor that does not answer holds nothing up: a new letter to the same account lies on the live
// anchor at once, and the anchor is asked by one letter at a time, not by each in turn.
func TestOwedLettersDoNotHoldANewOne(t *testing.T) {
	w := newWorld(t)
	m := &anchors{mailFake: mailFake{w: w}, refuse: map[byte]error{}, put: map[byte][][]byte{},
		book: PeerAddresses{Private: []MailTarget{queue(1), queue(2)}, Recovery: []MailTarget{queue(9)}}}
	slow := &slowAnchor{anchors: m}
	w.tune = func(sc *ServiceConfig) { sc.Mail, sc.Addresses, sc.Reach = slow, m, m }
	a := w.newPeer()
	w.tune = nil
	b := w.newPeer()
	w.down[b.self.Device] = true
	m.down(1, true)
	for range 10 {
		w.send(a, b, "owed")
		w.later(a, time.Second)
	}
	hold := make(chan struct{})
	slow.hung.Store(&hold)
	w.clock.Add(hintFirst + time.Minute)
	m.down(1, false)
	before := len(m.at(2))
	id := w.send(a, b, "new")
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.tick(a)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		close(hold)
		<-done
		t.Fatal("the pass waits for the anchor that does not answer")
	}
	for deadline := time.Now().Add(5 * time.Second); len(m.at(2)) == before && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if len(m.at(2)) <= before || status(a, id) != StateMailbox {
		t.Errorf("the new letter: %v, %d new on the live anchor", status(a, id), len(m.at(2))-before)
	}
	close(hold)
	a.svc.Wait()
	if n := slow.most.Load(); n > 2 { // one debt at a time, and the first try of the new letter
		t.Errorf("%d askings of the silent anchor at once", n)
	}
}

// Only the letters of people owe an anchor.
func TestACallAndAReceiptOweNothing(t *testing.T) {
	w, a, _, _ := away(t)
	for name, it := range map[string]*item{"call": {Call: true}, "receipt": {Receipt: true, Control: true}, "wire": {Wire: true}} {
		a.svc.mu.Lock()
		a.svc.oweLocked(it, []MailTarget{queue(1)}, nil, w.clock.Now())
		a.svc.mu.Unlock()
		if len(it.Owed) != 0 {
			t.Errorf("a %s owes %d queues", name, len(it.Owed))
		}
	}
}

// The second anchor is dead and fifty letters are on their way to it: neither they nor a letter typed now wait for it.
func TestADeadSecondAnchorHoldsNoLetter(t *testing.T) {
	w := newWorld(t)
	m := &anchors{mailFake: mailFake{w: w}, refuse: map[byte]error{}, put: map[byte][][]byte{},
		book: PeerAddresses{Private: []MailTarget{queue(1), queue(2)}, Recovery: []MailTarget{queue(9)}}}
	slow := &slowAnchor{anchors: m, queue: 2}
	w.tune = func(sc *ServiceConfig) { sc.Mail, sc.Addresses, sc.Reach = slow, m, m }
	a := w.newPeer()
	w.tune = nil
	b := w.newPeer()
	w.down[b.self.Device] = true
	hold := make(chan struct{})
	slow.hung.Store(&hold)
	defer func() { close(hold); a.svc.Wait() }()
	for range 50 {
		w.send(a, b, "old")
	}
	tick := func() {
		t.Helper()
		done := make(chan struct{})
		go func() {
			defer close(done)
			w.tick(a)
		}()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("the pass waits for the dead anchor")
		}
	}
	tick()
	w.clock.Add(SecondAnchorAfter + time.Second)
	tick() // the second anchor of the fifty is due
	before := len(m.at(1))
	if before != 50 {
		t.Fatalf("%d of 50 on the live anchor", before)
	}
	id := w.send(a, b, "new")
	tick()
	if len(m.at(1)) != before+1 || status(a, id) != StateMailbox {
		t.Errorf("the new letter: %v, %d new on the live anchor", status(a, id), len(m.at(1))-before)
	}
}

// A first anchor that did not answer is not waited for again by the next letter.
func TestANewLetterDoesNotWaitForAnAnchorKnownToBeDead(t *testing.T) {
	w := newWorld(t)
	m := &anchors{mailFake: mailFake{w: w}, refuse: map[byte]error{}, put: map[byte][][]byte{},
		book: PeerAddresses{Private: []MailTarget{queue(1), queue(2)}, Recovery: []MailTarget{queue(9)}}}
	slow := &slowAnchor{anchors: m}
	w.tune = func(sc *ServiceConfig) { sc.Mail, sc.Addresses, sc.Reach = slow, m, m }
	a := w.newPeer()
	w.tune = nil
	b := w.newPeer()
	w.down[b.self.Device] = true
	hold := make(chan struct{})
	slow.hung.Store(&hold)
	defer func() { close(hold); a.svc.Wait() }()
	w.send(a, b, "finds out")
	w.tick(a)
	w.send(a, b, "knows")
	start := time.Now()
	w.tick(a)
	if took := time.Since(start); took > time.Second || len(m.at(2)) != 2 {
		t.Errorf("the second letter took %v, %d on the live anchor", took, len(m.at(2)))
	}
}

// The bound is on what is owed to an anchor that refuses: every letter still reaches a second anchor that is only slow.
func TestLettersToASlowSecondAnchorAreNotBounded(t *testing.T) {
	defer func(n, all int) { maxOwedPerAccount, maxOwed = n, all }(maxOwedPerAccount, maxOwed)
	maxOwedPerAccount, maxOwed = 3, 3
	w := newWorld(t)
	m := &anchors{mailFake: mailFake{w: w}, refuse: map[byte]error{}, put: map[byte][][]byte{},
		book: PeerAddresses{Private: []MailTarget{queue(1), queue(2)}, Recovery: []MailTarget{queue(9)}}}
	slow := &slowAnchor{anchors: m, queue: 2, late: true}
	w.tune = func(sc *ServiceConfig) { sc.Mail, sc.Addresses, sc.Reach = slow, m, m }
	a := w.newPeer()
	w.tune = nil
	b := w.newPeer()
	w.down[b.self.Device] = true
	hold := make(chan struct{})
	slow.hung.Store(&hold)
	for range 8 {
		w.send(a, b, "both")
	}
	w.tick(a)
	w.clock.Add(SecondAnchorAfter + time.Second)
	w.tick(a)
	close(hold)
	a.svc.Wait()
	if len(m.at(2)) != 8 {
		t.Errorf("%d of 8 on the second anchor", len(m.at(2)))
	}
}

// perAccount is an address book with queues of its own for every account.
type perAccount struct {
	*anchors
	of map[[32]byte][]MailTarget
}

func (p *perAccount) Addresses(to [32]byte) PeerAddresses {
	return PeerAddresses{Private: p.of[to]}
}

// The pause is of one account on one anchor: a queue of x that is full holds up nothing of y on the same relay.
func TestAFullQueueOfOneAccountPausesNoOther(t *testing.T) {
	w := newWorld(t)
	m := &anchors{mailFake: mailFake{w: w}, refuse: map[byte]error{1: errors.New("queue full")}, put: map[byte][][]byte{}}
	book := &perAccount{anchors: m, of: map[[32]byte][]MailTarget{}}
	w.tune = func(sc *ServiceConfig) { sc.Mail, sc.Addresses, sc.Reach = m, book, m }
	a := w.newPeer()
	w.tune = nil
	x, y := w.newPeer(), w.newPeer()
	w.down[x.self.Device], w.down[y.self.Device] = true, true
	on := func(relay, q byte) MailTarget {
		t := queue(q)
		t.Relay = [32]byte{relay}
		return t
	}
	book.of[x.self.Node] = []MailTarget{on(1, 1), on(2, 2)}
	book.of[y.self.Node] = []MailTarget{on(2, 3), on(1, 4)}
	w.send(a, x, "x")
	w.later(a, 0)
	for range 4 { // the pause of x's queue grows to minutes
		w.later(a, hintCap)
	}
	w.send(a, y, "y")
	w.later(a, 0)
	w.later(a, SecondAnchorAfter+time.Second)
	if len(m.at(4)) != 1 {
		t.Errorf("%d letters of y on its second anchor, on the relay where x's queue is full", len(m.at(4)))
	}
}

// A relay that is silent does not take every worker, however many accounts have a queue there.
func TestASilentRelayTakesOnlyItsShareOfTheWorkers(t *testing.T) {
	w := newWorld(t)
	m := &anchors{mailFake: mailFake{w: w}, refuse: map[byte]error{}, put: map[byte][][]byte{}}
	slow := &slowAnchor{anchors: m, queue: 2, late: true}
	book := &perAccount{anchors: m, of: map[[32]byte][]MailTarget{}}
	w.tune = func(sc *ServiceConfig) { sc.Mail, sc.Addresses, sc.Reach = slow, book, m }
	a := w.newPeer()
	w.tune = nil
	hold := make(chan struct{})
	slow.hung.Store(&hold)
	for i := range byte(hintPerRelay + 3) {
		p := w.newPeer()
		w.down[p.self.Device] = true
		first, second := queue(1), queue(2)
		first.Queue[1], second.Queue[1] = i, i
		book.of[p.self.Node] = []MailTarget{first, second}
		w.send(a, p, "to each")
	}
	w.tick(a)
	w.clock.Add(SecondAnchorAfter + time.Second)
	w.tick(a)
	time.Sleep(200 * time.Millisecond) // the askings that may start have started
	if n := slow.most.Load(); n != hintPerRelay {
		t.Errorf("%d askings of one relay at once, want %d", n, hintPerRelay)
	}
	close(hold)
	a.svc.Wait()
}
