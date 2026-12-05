package chat

import (
	"context"
	"slices"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// An announcement of a room that starts the chat session and is dropped by its time must not take
// the start of the session with it: what is written after it, or waits behind it, still arrives.
func TestWhatFollowsADroppedAnnouncementStillArrives(t *testing.T) {
	for _, c := range []struct {
		name            string
		behind, restart bool
	}{{name: "written later"}, {name: "waiting behind it", behind: true}, {name: "written after a restart", restart: true}} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			a, b := w.newPeer(), w.newPeer()
			w.down[b.self.Device], w.mailDown = true, true
			if _, err := a.svc.Send(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{Metadata: `fogcall2:{"v":1,"k":"alive","r":"room"}`}); err != nil {
				t.Fatal(err)
			}
			w.later(a, 0)
			if c.behind {
				w.send(a, b, "after it")
				w.later(a, 30*time.Second)
			}
			w.later(a, 2*time.Minute)
			if c.restart {
				a.restart()
			}
			w.down[b.self.Device], w.mailDown = false, false
			if !c.behind {
				w.send(a, b, "after it")
			}
			for range 12 {
				w.later(a, 10*time.Minute)
				w.later(b, time.Second)
			}
			if !slices.Contains(b.texts(), "after it") {
				t.Fatalf("the letter did not come: %q", b.texts())
			}
		})
	}
}
