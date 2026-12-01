package chat

import (
	"context"
	"testing"
	"time"
)

// A pass of the outbox calls those who are away for a long time. Neither another pass nor a caller
// with a deadline of its own stands behind it.

// hangLink is the world's link on which a call to a held device does not come back until the device
// is released or the caller gives up.
type hangLink struct {
	linkFake
	held    map[[32]byte]chan struct{}
	entered chan [32]byte
}

func (l *hangLink) Deliver(ctx context.Context, device [32]byte, env []byte) (uint32, error) {
	if gate := l.held[device]; gate != nil {
		select {
		case l.entered <- device:
		default:
		}
		select {
		case <-gate:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	return l.linkFake.Deliver(ctx, device, env)
}

// hangWorld is a sender whose calls to held devices hang, and two more people: away and here.
func hangWorld(t *testing.T) (w *world, from, away, here *peer, l *hangLink) {
	t.Helper()
	w = newWorld(t)
	away, here = w.newPeer(), w.newPeer()
	l = &hangLink{held: map[[32]byte]chan struct{}{}, entered: make(chan [32]byte, 8)}
	w.tune = func(c *ServiceConfig) { l.w, l.from, c.Link = w, from, l }
	from = w.newPeer()
	l.from = from
	return w, from, away, here, l
}

// startStuckPass runs a pass that hangs on the call to p and returns once it is in it.
func startStuckPass(t *testing.T, from, p *peer, l *hangLink) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = from.svc.Tick(ctx)
	}()
	select {
	case <-l.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the pass did not call the one who is away")
	}
	return func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("the pass did not end when it was cancelled")
		}
	}
}

// within runs f and fails when it takes longer than d.
func within(t *testing.T, d time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Errorf("%s: not done within %s", what, d)
	}
}

func (p *peer) statusOf(id [16]byte) State {
	p.evMu.Lock()
	defer p.evMu.Unlock()
	return p.status[id]
}

func TestPassDoesNotStandBehindOneWhoIsAway(t *testing.T) {
	w, from, away, here, l := hangWorld(t)
	l.held[away.self.Device] = make(chan struct{})
	w.send(from, away, "тому, кто ушёл")
	stop := startStuckPass(t, from, away, l)
	defer stop()

	id := w.send(from, here, "тому, кто здесь")
	within(t, 3*time.Second, "the next pass", func() { _ = from.svc.Tick(context.Background()) })
	if got := from.statusOf(id); got != StateDelivered {
		t.Fatalf("the message for the one who is here: state %d, want delivered", got)
	}
}

func TestPassKeepsItsDeadlineBehindAStuckOne(t *testing.T) {
	w, from, away, _, l := hangWorld(t)
	l.held[away.self.Device] = make(chan struct{})
	w.send(from, away, "тому, кто ушёл")
	stop := startStuckPass(t, from, away, l)
	defer stop()

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	within(t, 3*time.Second, "a pass with a deadline", func() { _ = from.svc.Tick(ctx) })
}

// A stop pushes the words of leaving: the one they are for gets them even when a worker has that
// account just then, and one who is away costs the stop no more than its budget.
func TestFlushWaitsForTheOneTheWordIsForAndNoLongerThanItsBudget(t *testing.T) {
	w, from, away, here, l := hangWorld(t)
	gate := make(chan struct{})
	l.held[away.self.Device] = make(chan struct{})
	l.held[here.self.Device] = gate
	w.send(from, away, "тому, кто ушёл")
	w.send(from, here, "обычное")
	ctx, cancel := context.WithCancel(context.Background())
	from.svc.Dispatch(ctx)
	defer from.svc.Wait()
	defer cancel()
	for i := 0; i < 2; i++ {
		select {
		case <-l.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("the workers did not call both")
		}
	}

	word := w.send(from, here, "я ухожу")
	go func() {
		time.Sleep(200 * time.Millisecond) // the worker that has the account is still busy when the stop comes
		close(gate)
	}()
	const budget = time.Second
	exit, done := context.WithTimeout(context.Background(), budget)
	defer done()
	within(t, budget+2*time.Second, "the flush of a stop", func() {
		from.svc.Flush(exit, [][32]byte{here.self.Node, away.self.Node})
	})
	if got := from.statusOf(word); got != StateDelivered {
		t.Fatalf("the word of leaving: state %d, want delivered", got)
	}
}

// A stop calls only those it has a word for: what else is due stays in the outbox.
func TestFlushCallsOnlyThoseItIsFor(t *testing.T) {
	w, from, away, here, l := hangWorld(t)
	l.held[away.self.Device] = make(chan struct{})
	other := w.send(from, away, "тому, кто ушёл")
	word := w.send(from, here, "я ухожу")
	within(t, 3*time.Second, "a flush of one account", func() {
		exit, done := context.WithTimeout(context.Background(), time.Minute)
		defer done()
		from.svc.Flush(exit, [][32]byte{here.self.Node})
	})
	if got := from.statusOf(word); got != StateDelivered {
		t.Fatalf("the word: state %d, want delivered", got)
	}
	select {
	case <-l.entered:
		t.Fatal("the flush called one it has no word for")
	default:
	}
	if got := from.statusOf(other); got != StateWaiting {
		t.Fatalf("what else was due: state %d, want waiting", got)
	}
}

func TestDispatchDoesNotWaitForTheNetwork(t *testing.T) {
	w, from, away, here, l := hangWorld(t)
	l.held[away.self.Device] = make(chan struct{})
	w.send(from, away, "тому, кто ушёл")
	ctx, cancel := context.WithCancel(context.Background())
	defer from.svc.Wait()
	defer cancel()
	within(t, 3*time.Second, "the first dispatch", func() { from.svc.Dispatch(ctx) })
	select {
	case <-l.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no worker called the one who is away")
	}
	id := w.send(from, here, "тому, кто здесь")
	within(t, 3*time.Second, "the next dispatch", func() { from.svc.Dispatch(ctx) })
	for end := time.Now().Add(3 * time.Second); from.statusOf(id) != StateDelivered; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the message for the one who is here: state %d, want delivered", from.statusOf(id))
		}
	}
}
