package chat

import (
	"context"
	"testing"
	"time"
)

// A session whose path is gone says nothing until DeliverTimeout. With no mailbox to take the letter
// meanwhile, a way to the contact (the network came back, a session opened) does not wait for that:
// the call goes at once (NETWORK-RETURN, the letter to a returned client).
func TestAWayToTheContactDoesNotWaitForASessionThatSaysNothing(t *testing.T) {
	w, a, b, l := racing(t)
	w.mailDown = true
	never := make(chan struct{})
	t.Cleanup(func() { close(never) })
	l.mu.Lock()
	l.open[b.self.Device] = true
	l.hang[b.self.Device] = never
	l.mu.Unlock()
	id := w.send(a, b, "into the silence")
	done := make(chan struct{})
	go func() { defer close(done); _ = a.svc.Tick(context.Background()) }()
	eventually(t, "the letter is sent over the session", func() bool { o, _ := l.counts(); return o > 0 })
	time.Sleep(3 * DirectHedge) // the hedge went by and the mailbox did not take the letter
	a.svc.RetryNow(&b.self.Node)
	eventually(t, "the call delivers the letter without the silent session", func() bool { return status(a, id) == StateDelivered })
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the pass is still held by the silent session")
	}
}
