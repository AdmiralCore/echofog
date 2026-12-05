package chat

import (
	"context"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// An announcement of a room is of the moment: one that could not leave within a minute does not leave.
func TestARoomAnnouncementIsNotCarriedAfterAMinute(t *testing.T) {
	for _, c := range []struct {
		name  string
		after time.Duration
		came  int
	}{{"within the minute", 50 * time.Second, 1}, {"after it", 61 * time.Second, 0}} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			a, b := w.newPeer(), w.newPeer()
			w.down[b.self.Device], w.mailDown = true, true
			if _, err := a.svc.Send(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{Metadata: `fogcall2:{"v":1,"k":"alive","r":"room"}`}); err != nil {
				t.Fatal(err)
			}
			w.later(a, 0)
			w.down[b.self.Device], w.mailDown = false, false
			w.later(a, c.after)
			if n := len(b.inbox); n != c.came {
				t.Fatalf("%d announcements came, want %d", n, c.came)
			}
		})
	}
}
