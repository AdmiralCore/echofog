package chat

import (
	"context"
	"slices"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

const roomAlive = `fogcall2:{"v":1,"k":"alive","r":"room"}`

func announce(t *testing.T, a, b *peer) {
	t.Helper()
	if _, err := a.svc.Send(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{Metadata: roomAlive}); err != nil {
		t.Fatal(err)
	}
}

// inits says of each envelope deposited for p whether it starts a session.
func (w *world) inits(p *peer) (out []bool) {
	w.t.Helper()
	for _, env := range w.mail[p.self.Node] {
		raw, err := p.cr.OpenEnvelope(p.self.Node, env)
		if err != nil {
			w.t.Fatal(err)
		}
		in, err := chatpb.ParseInner(raw)
		if err != nil {
			w.t.Fatal(err)
		}
		out = append(out, len(in.PqxdhInit) > 0)
	}
	return out
}

// A mailbox that takes the announcement that starts the session may lose it, or keep it past its term:
// the letter of a person written afterwards still arrives.
func TestALetterArrivesThoughTheMailboxLostTheStart(t *testing.T) {
	for _, c := range []struct {
		name            string
		away            time.Duration
		behind, restart bool
	}{
		{name: "lost at once", away: time.Minute},
		{name: "past its term", away: 8 * 24 * time.Hour},
		{name: "lost, then a restart", away: time.Minute, restart: true},
		{name: "written behind it", away: time.Minute, behind: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			a, b := w.newPeer(), w.newPeer()
			w.down[b.self.Device] = true
			announce(t, a, b)
			w.later(a, 0)
			if c.behind {
				w.send(a, b, "after it")
				w.later(a, 0)
			}
			w.later(a, 2*time.Minute) // a pass gives the announcement up while it lies there
			w.later(a, c.away)
			if c.restart {
				a.restart()
			}
			w.mail[b.self.Node] = nil
			w.down[b.self.Device] = false
			if !c.behind {
				w.send(a, b, "after it")
			}
			for range 12 {
				w.later(a, 10*time.Minute)
				w.drain(b)
				w.later(b, time.Second)
			}
			if !slices.Contains(b.texts(), "after it") {
				t.Fatalf("the letter did not come: %q", b.texts())
			}
		})
	}
}

// While the mailbox keeps the start, further announcements follow it without a new session; past its
// term the next one starts anew.
func TestAnnouncementsStartAnewOnlyPastTheTermOfTheMailbox(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	w.down[b.self.Device] = true
	announce(t, a, b)
	w.later(a, 0)
	w.later(a, 2*time.Minute)
	w.mail[b.self.Node] = nil
	announce(t, a, b)
	w.later(a, 0)
	if got := w.inits(b); len(got) == 0 || slices.Contains(got, true) {
		t.Fatalf("within the term: %v", got)
	}
	w.later(a, 2*time.Minute)
	w.later(a, 8*24*time.Hour)
	w.mail[b.self.Node] = nil
	announce(t, a, b)
	w.later(a, 0)
	if got := w.inits(b); len(got) == 0 || slices.Contains(got, false) {
		t.Fatalf("past the term: %v", got)
	}
}
