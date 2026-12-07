package chat

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mailbox"
)

// A tells B its queue before B has taken A as a contact, and never tells it again: B must keep it. A blocked account's
// queue is not kept.
func TestAQueueAnnouncedBeforeTheRequestIsTakenIsKept(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		w := newWorld(t)
		dir := NewMemMailDirectory()
		w.tune = func(c *ServiceConfig) {
			c.MailDir = dir
			c.IsContact = func([32]byte) bool { return false }
			c.IsBlocked = func([32]byte) bool { return blocked }
		}
		a, b := w.newPeer(), w.newPeer()
		w.send(a, b, "hello")
		w.tick(a)
		_ = a.svc.AnnounceQueue(b.self.Node, mailbox.QueueRef{Relay: [32]byte{7}, Queue: [16]byte{8}, Expires: w.clock.Now().Add(9 * 24 * time.Hour)}, nil)
		w.tick(a)
		if _, ok := dir.Get(a.self.Node); ok == blocked {
			t.Fatalf("blocked %v: kept %v", blocked, ok)
		}
	}
}
