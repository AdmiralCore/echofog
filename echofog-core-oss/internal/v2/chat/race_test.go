package chat

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// ways is the direct link of a node that knows which sessions it holds: DeliverOpen writes to one of
// them and calls nobody, Deliver calls first.
type ways struct {
	linkFake
	mu     sync.Mutex
	open   map[[32]byte]bool          // devices there is a session with
	hang   map[[32]byte]chan struct{} // what a send over the session waits for
	answer *uint32                    // what a send over the session is answered with, when set
	broken bool                       // every send over a session ends in an error
	gate   map[[32]byte]chan struct{} // what a call waits for
	// opened and calls count the sends over an open session and the calls
	opened, calls int
	urgent        int    // the sends that were marked urgent
	marks         []byte // of each send, in order: 'p' a page, 'l' any other
	noPages       bool   // catch-up gets no turn: nothing of it is written
	// holdNext keeps back the next envelope that is sent, and holding every one kept back so far; lie delivers and
	// answers that it was refused.
	holdNext, holding, lie bool
	held                   [][]byte
}

// markLocked notes how a send was marked. l.mu is held.
func (l *ways) markLocked(ctx context.Context) {
	if isUrgent(ctx) {
		l.urgent++
	}
	m := byte('l')
	if classOf(ctx) == classBulk {
		m = 'p'
	}
	l.marks = append(l.marks, m)
}

func (l *ways) wait(ctx context.Context, ch chan struct{}) error {
	if ch == nil {
		return nil
	}
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *ways) DeliverOpen(ctx context.Context, device [32]byte, env []byte) (uint32, error) {
	l.mu.Lock()
	open, hang, broken := l.open[device], l.hang[device], l.broken
	if l.keptLocked(env) {
		l.mu.Unlock()
		return 0, ErrNotConnected
	}
	if l.noPages && classOf(ctx) == classBulk {
		l.mu.Unlock()
		return 0, ErrNotConnected
	}
	if open {
		l.opened++
		l.markLocked(ctx)
	}
	l.mu.Unlock()
	if !open {
		return 0, ErrNotConnected
	}
	if broken {
		return 0, errors.New("the session has no path")
	}
	if err := l.wait(ctx, hang); err != nil {
		return 0, err
	}
	l.mu.Lock()
	answer := l.answer
	l.mu.Unlock()
	if answer != nil {
		return *answer, nil
	}
	return l.carry(ctx, device, env)
}

func (l *ways) Deliver(ctx context.Context, device [32]byte, env []byte) (uint32, error) {
	l.mu.Lock()
	gate := l.gate[device]
	if l.keptLocked(env) {
		l.mu.Unlock()
		return 0, ErrNotConnected
	}
	if l.noPages && classOf(ctx) == classBulk {
		l.mu.Unlock()
		return 0, ErrPaceFull
	}
	l.calls++
	l.markLocked(ctx)
	l.mu.Unlock()
	if err := l.wait(ctx, gate); err != nil {
		return 0, err
	}
	return l.carry(ctx, device, env)
}

// keptLocked says whether env is kept back. l.mu is held.
func (l *ways) keptLocked(env []byte) bool {
	kept := slices.ContainsFunc(l.held, func(h []byte) bool { return bytes.Equal(h, env) })
	if l.holdNext && !kept {
		l.holdNext, kept = false, true
		l.held = append(l.held, bytes.Clone(env))
	}
	return l.holding && kept
}

func (l *ways) carry(ctx context.Context, device [32]byte, env []byte) (uint32, error) {
	st, err := l.linkFake.Deliver(ctx, device, env)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lie && err == nil {
		return chatpb.StatusRefused, nil
	}
	return st, err
}

func (l *ways) urgentSends() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.urgent
}

// marked is the marks of the sends made after the first n of them.
func (l *ways) marked(n int) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return string(l.marks[n:])
}

func (l *ways) counts() (opened, calls int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.opened, l.calls
}

func (w *world) deposits(to *peer) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, s := range w.sent {
		if s.viaMBX && s.to == to.self.Node {
			n++
		}
	}
	return n
}

// racing makes a and b, where a knows its sessions.
func racing(t *testing.T) (w *world, a, b *peer, l *ways) {
	t.Helper()
	w = newWorld(t)
	l = &ways{open: map[[32]byte]bool{}, hang: map[[32]byte]chan struct{}{}, gate: map[[32]byte]chan struct{}{}}
	first := true
	w.tune = func(sc *ServiceConfig) {
		if first { // a, the one that is built first
			l.linkFake = *sc.Link.(*linkFake)
			sc.Link, first = l, false
		}
	}
	a, b = w.newPeer(), w.newPeer()
	return w, a, b, l
}

// pass runs one pass of a and fails when it takes longer than limit.
func (w *world) pass(p *peer, limit time.Duration) {
	w.t.Helper()
	done := make(chan error, 1)
	go func() { done <- p.svc.Tick(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			w.t.Fatalf("Tick: %v", err)
		}
	case <-time.After(limit):
		w.t.Fatalf("the pass did not come back within %v", limit)
	}
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatalf("never: %s", what)
}

func status(p *peer, id [16]byte) State {
	st, _ := p.svc.Status(id)
	return st
}

// established sends one letter over an open session, so that both have the chat session and what
// follows is a ratchet message.
func established(t *testing.T, w *world, a, b *peer, l *ways) {
	t.Helper()
	l.open[b.self.Device] = true
	// with the mailbox shut the pass waits for the session, however long a loaded machine takes to
	// start the chat session: this letter must leave no deposit behind
	w.mailDown = true
	id := w.send(a, b, "hello")
	w.pass(a, 10*time.Second)
	w.mailDown = false
	if st := status(a, id); st != StateDelivered {
		t.Fatalf("the first letter: %v", st)
	}
}

func TestAHealthySessionCarriesTheLettersAndCallsNobody(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	for _, s := range []string{"one", "two", "three"} {
		id := w.send(a, b, s)
		w.pass(a, 5*time.Second)
		a.svc.Wait() // the mailbox may take the letter before the session answers
		if st := status(a, id); st != StateDelivered {
			t.Fatalf("%s: %v", s, st)
		}
	}
	if n := w.deposits(b); n != 3 {
		t.Fatalf("%d deposits, want one of each letter", n)
	}
	if _, calls := l.counts(); calls != 0 {
		t.Fatalf("%d calls with an open session", calls)
	}
}

// A sync of conversations is no letter of a person: over a session that answers it spends no quota
// of the mailbox, whatever its size.
func TestAConvSyncOverAHealthySessionIsNotDeposited(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	for _, size := range []int{100, 100, 30 << 10} {
		id, err := a.svc.Send(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{Timestamp: 1_800_000_000, ConvSync: bytes.Repeat([]byte{7}, size)})
		if err != nil {
			t.Fatal(err)
		}
		w.pass(a, 5*time.Second)
		a.svc.Wait()
		if st := status(a, id); st != StateDelivered {
			t.Fatalf("%d bytes: %v", size, st)
		}
	}
	if n := w.deposits(b); n != 0 {
		t.Fatalf("%d deposits for syncs over a healthy session", n)
	}
}

func TestWithoutASessionTheLetterGoesToTheMailboxWithoutACall(t *testing.T) {
	w, a, b, l := racing(t)
	id := w.send(a, b, "to the box")
	w.pass(a, 5*time.Second)
	if st := status(a, id); st != StateMailbox {
		t.Fatalf("status %v, want in the mailbox", st)
	}
	if _, calls := l.counts(); calls != 0 {
		t.Fatalf("%d calls before the mailbox, want none", calls)
	}
	if n := w.deposits(b); n != 1 {
		t.Fatalf("%d deposits, want 1", n)
	}
	// no receipt for ten seconds: one attempt that calls
	w.clock.Add(CallAfter - time.Second)
	w.pass(a, 5*time.Second)
	if _, calls := l.counts(); calls != 0 {
		t.Fatalf("a call %v after the deposit", CallAfter-time.Second)
	}
	l.mu.Lock()
	l.gate[b.self.Device] = make(chan struct{})
	l.mu.Unlock()
	w.clock.Add(time.Second)
	w.pass(a, 5*time.Second)
	eventually(t, "the call", func() bool { _, c := l.counts(); return c == 1 })
	// the call hangs: a new letter to the same contact does not wait for it
	id2 := w.send(a, b, "typed during the call")
	w.pass(a, 5*time.Second)
	if st := status(a, id2); st != StateMailbox {
		t.Fatalf("the letter typed during a call: %v", st)
	}
	close(l.gate[b.self.Device])
	eventually(t, "the call delivers", func() bool { return status(a, id) == StateDelivered })
	if n := w.deposits(b); n != 2 {
		t.Fatalf("%d deposits of two letters, want 2", n)
	}
}

func TestAHangingSessionDoesNotHoldTheLetter(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	hang := make(chan struct{})
	l.mu.Lock()
	l.hang[b.self.Device] = hang
	l.mu.Unlock()
	id := w.send(a, b, "past the silence")
	began := time.Now()
	w.pass(a, 5*time.Second)
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("the letter was in the box after %v, want at once", took)
	}
	if st := status(a, id); st != StateMailbox {
		t.Fatalf("status %v", st)
	}
	if n := w.deposits(b); n != 1 {
		t.Fatalf("%d deposits, want 1", n)
	}
	// the session answers after all: the letter is delivered, and nothing waits for the pass
	close(hang)
	eventually(t, "the late answer counts", func() bool { return status(a, id) == StateDelivered })
	a.svc.Wait()
	if s := a.svc.Stats(); s.Outbox != 0 || a.svc.Recount().Outbox != 0 {
		t.Fatalf("the outbox counts %d, the store %d, want none", s.Outbox, a.svc.Recount().Outbox)
	}
}

// slowMail takes a deposit when it is let to: its answer may come after the letter was confirmed.
type slowMail struct {
	mailFake
	gate chan struct{}
}

func (m *slowMail) Deposit(ctx context.Context, node [32]byte, env []byte) error {
	select {
	case <-m.gate:
	case <-ctx.Done():
		return ctx.Err()
	}
	return m.mailFake.Deposit(ctx, node, env)
}

func TestALateStoredDoesNotTakeADeliveredLetterBack(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	m := &slowMail{mailFake: mailFake{w: w}, gate: make(chan struct{})}
	a.svc.cfg.Mail = m
	hang := make(chan struct{})
	l.mu.Lock()
	l.hang[b.self.Device] = hang
	l.mu.Unlock()
	id := w.send(a, b, "both ways, slowly")
	go func() { time.Sleep(DirectHedge + 200*time.Millisecond); close(hang) }()
	w.pass(a, 5*time.Second) // comes back on the first success, which is the direct one
	if st := status(a, id); st != StateDelivered {
		t.Fatalf("status %v", st)
	}
	close(m.gate)
	a.svc.Wait()
	if st := status(a, id); st != StateDelivered {
		t.Fatalf("status %v after the mailbox answered late", st)
	}
	if s, r := a.svc.Stats(), a.svc.Recount(); s.Outbox != 0 || r.Outbox != 0 || s.Bytes != 0 {
		t.Fatalf("counted %d items and %d bytes, %d in the store", s.Outbox, s.Bytes, r.Outbox)
	}
}

func TestAMailboxThatRefusesLeavesTheCall(t *testing.T) {
	w, a, b, l := racing(t)
	w.mailDown = true
	id := w.send(a, b, "no box")
	w.pass(a, 5*time.Second)
	if st := status(a, id); st != StateDelivered {
		t.Fatalf("status %v", st)
	}
	if _, calls := l.counts(); calls != 1 {
		t.Fatalf("%d calls, want 1", calls)
	}
}

// A session that fails and a mailbox that refuses: the call that makes a new way is still made.
func TestABrokenSessionAndNoMailboxLeaveTheCall(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	l.mu.Lock()
	l.broken = true
	l.mu.Unlock()
	w.mailDown = true
	id := w.send(a, b, "neither")
	w.pass(a, 5*time.Second)
	if st := status(a, id); st != StateDelivered {
		t.Fatalf("status %v", st)
	}
}

// The first letter to a device starts the chat session. What follows it may not get there first by
// another way: the recipient could not open it and would drop it from its mailbox.
func TestNothingOvertakesTheLetterThatStartsTheSession(t *testing.T) {
	w, a, b, l := racing(t)
	w.send(a, b, "one")
	w.pass(a, 5*time.Second) // no session: "one" is in the box
	a.svc.Wait()             // its direct try may outlast the pass: it must not find the session below
	l.mu.Lock()
	l.open[b.self.Device] = true // a session appears
	l.mu.Unlock()
	two := w.send(a, b, "two")
	w.pass(a, 5*time.Second)
	if opened, _ := l.counts(); opened != 0 {
		t.Fatal("the second letter went straight, ahead of the one that starts the session")
	}
	if st := status(a, two); st != StateMailbox {
		t.Fatalf("the second letter: %v", st)
	}
	for _, st := range w.drain(b) {
		if st != chatpb.StatusOK {
			t.Fatalf("the mailbox of b: %v", st)
		}
	}
	b.evMu.Lock()
	got := b.texts()
	b.evMu.Unlock()
	if len(got) != 2 || got[0] != "one" || got[1] != "two" {
		t.Fatalf("b got %v", got)
	}
}

// With no mailbox that takes them, the second letter waits for the first and does not go ahead.
func TestTheSecondLetterWaitsForAFirstThatIsNowhere(t *testing.T) {
	w, a, b, l := racing(t)
	w.mailDown, w.down[b.self.Device] = true, true
	one := w.send(a, b, "one")
	w.pass(a, 5*time.Second)
	two := w.send(a, b, "two")
	w.down[b.self.Device] = false
	l.mu.Lock()
	l.open[b.self.Device] = true
	l.mu.Unlock()
	w.pass(a, 5*time.Second)
	if opened, _ := l.counts(); opened != 0 {
		t.Fatal("the second letter went ahead of the first")
	}
	w.clock.Add(time.Minute)
	w.pass(a, 5*time.Second)
	w.clock.Add(time.Minute)
	w.pass(a, 5*time.Second)
	if status(a, one) != StateDelivered || status(a, two) != StateDelivered {
		t.Fatalf("after the way came back: %v, %v", status(a, one), status(a, two))
	}
}

// A new envelope of a letter that waits in the mailbox is another blob: it is deposited, once.
func TestANewEnvelopeIsDepositedAgainAndTheSameOneIsNot(t *testing.T) {
	w, a, b, _ := racing(t)
	w.down[b.self.Device] = true
	w.send(a, b, "kept")
	w.pass(a, 5*time.Second)
	for i := 0; i < 3; i++ {
		w.clock.Add(mailboxRetry + time.Second)
		w.pass(a, 5*time.Second)
		a.svc.Wait()
	}
	if n := w.deposits(b); n != 1 {
		t.Fatalf("%d deposits of one envelope, want 1", n)
	}
	a.svc.invalidate(b.self.Node) // the session changed: the envelope is made again
	w.clock.Add(mailboxRetry + time.Second)
	w.pass(a, 5*time.Second)
	a.svc.Wait()
	if n := w.deposits(b); n != 2 {
		t.Fatalf("%d deposits after a new envelope, want 2", n)
	}
}

// A receipt follows the same rule: without a session it does not wait for a call.
func TestAReceiptDoesNotWaitForACall(t *testing.T) {
	w := newWorld(t)
	l := &ways{open: map[[32]byte]bool{}, hang: map[[32]byte]chan struct{}{}, gate: map[[32]byte]chan struct{}{}}
	n := 0
	w.tune = func(sc *ServiceConfig) {
		if n++; n == 2 { // b answers
			l.linkFake = *sc.Link.(*linkFake)
			sc.Link = l
		}
	}
	a, b := w.newPeer(), w.newPeer()
	id := w.send(a, b, "read me")
	w.tick(a)
	w.down[a.self.Device] = true
	a.svc.cfg.Mail = &mailFake{w: w}
	b.svc.cfg.Mail = &mailFake{w: w}
	if status(a, id) != StateDelivered {
		// delivered directly by a's own link; the receipt is what is looked at here
		t.Fatalf("the letter: %v", status(a, id))
	}
	w.pass(b, 5*time.Second)
	if got := w.deposits(a); got != 1 {
		t.Fatalf("%d deposits of the receipt, want 1", got)
	}
	if _, calls := l.counts(); calls != 0 {
		t.Fatalf("%d calls before the receipt was in the box", calls)
	}
}

// The mailbox has the letter, the receipt says it is delivered, and only then the session that hung
// answers with a refusal: the letter stays delivered, and nothing counts it again.
func TestALateRefusalDoesNotBringADeliveredLetterBack(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	hang := make(chan struct{})
	refused := uint32(chatpb.StatusRefused)
	l.mu.Lock()
	l.hang[b.self.Device], l.answer = hang, &refused
	l.mu.Unlock()
	id := w.send(a, b, "answered late")
	w.pass(a, 5*time.Second)
	if st := status(a, id); st != StateMailbox {
		t.Fatalf("status %v, want in the mailbox", st)
	}
	a.svc.mu.Lock()
	it := a.svc.items[id]
	a.svc.mu.Unlock()
	a.svc.set(it, StateDelivered, time.Time{}) // the receipt
	close(hang)
	a.svc.Wait()
	if st := status(a, id); st != StateDelivered {
		t.Fatalf("status %v after the late refusal, want delivered", st)
	}
	if s, r := a.svc.Stats(), a.svc.Recount(); s.Outbox != 0 || r.Outbox != 0 {
		t.Fatalf("counted %d items, %d in the store, want none", s.Outbox, r.Outbox)
	}
}
