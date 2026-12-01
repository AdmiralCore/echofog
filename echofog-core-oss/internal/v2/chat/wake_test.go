package chat

import (
	"testing"
	"time"
)

func woken(s *Service) bool {
	select {
	case <-s.Woken():
		return true
	case <-time.After(200 * time.Millisecond):
		return false
	}
}

// What is queued is due now, and the node is told so instead of finding it at its next tick.
func TestSendWakesTheDispatcher(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	if woken(a.svc) {
		t.Fatal("woken with nothing queued")
	}
	w.send(a, b, "now")
	if !woken(a.svc) {
		t.Fatal("a letter was queued and nothing woke the dispatcher")
	}
	if woken(a.svc) {
		t.Fatal("one letter woke it twice")
	}
}

// Letters queued while the dispatcher is busy wake it once: the signal is not a queue.
func TestWakesAreCoalesced(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	for i := 0; i < 50; i++ {
		w.send(a, b, "x")
	}
	n := 0
	for woken(a.svc) {
		n++
	}
	if n != 1 {
		t.Fatalf("%d wakes for a burst of letters, want 1", n)
	}
}

// A way to the account that appeared (a session, the network back) makes what waits due, and wakes.
func TestRetryNowWakesTheDispatcher(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	w.down[b.self.Device], w.mailDown = true, true
	w.send(a, b, "later")
	woken(a.svc)
	w.tick(a) // fails: waits for a pause
	woken(a.svc)
	a.svc.RetryNow(nil)
	if !woken(a.svc) {
		t.Fatal("what waits was made due and nothing woke the dispatcher")
	}
}

// A letter queued for an account a worker has at the moment is not left to the next tick: the
// worker's end wakes the dispatcher.
func TestALetterQueuedForABusyAccountWakesWhenTheWorkerIsDone(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	woken(a.svc)
	release, _ := a.svc.claim(b.self.Node) // a worker has the account
	w.send(a, b, "while busy")
	woken(a.svc) // the wake of the send: the pick finds the account taken
	release()
	if !woken(a.svc) {
		t.Fatal("the worker ended with a letter due for its account and nothing woke the dispatcher")
	}
}
