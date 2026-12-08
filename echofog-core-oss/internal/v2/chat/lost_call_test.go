package chat

import (
	"testing"
	"time"
)

func calls(p *peer) (n int) {
	for _, in := range p.inbox {
		if in.Message.GetCall() != nil {
			n++
		}
	}
	return n
}

// A mailbox that lost the announcement that starts the session must not keep a recipient who is online
// from being rung: the invitation reaches them within two seconds.
func TestACallRingsThoughTheMailboxLostTheStart(t *testing.T) {
	for _, c := range []struct {
		name   string
		after  time.Duration
		behind bool
	}{{name: "a minute later", after: time.Minute}, {name: "a day later", after: 24 * time.Hour}, {name: "queued behind it", behind: true}} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			a, b := w.newPeer(), w.newPeer()
			w.down[b.self.Device] = true
			announce(t, a, b)
			w.later(a, 0)
			ring := func() {
				if _, err := a.svc.SendCall(b.self.Node, invite("call_x")); err != nil {
					t.Fatal(err)
				}
			}
			if c.behind {
				w.later(a, 30*time.Second)
				ring()
				w.later(a, 0)
				w.mail[b.self.Node] = nil
				w.down[b.self.Device] = false
				w.later(a, 31*time.Second) // a pass gives the announcement up while the invitation waits
			} else {
				w.later(a, 2*time.Minute)
				w.mail[b.self.Node] = nil
				w.down[b.self.Device] = false
				w.later(a, c.after)
				ring()
				w.later(a, 0)
			}
			w.later(a, time.Second)
			w.later(a, time.Second)
			if calls(b) == 0 {
				t.Fatal("no invitation came")
			}
		})
	}
}

// What starts the session anew while its start may still lie in a mailbox: what lasts, and what asks
// for an answer at once.
func TestWhatRenewsAStartLeftInAMailbox(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	for _, c := range []struct {
		name string
		it   item
		want bool
	}{
		{"a letter", item{}, true},
		{"a call signal", item{Call: true, Until: 1}, true},
		{"a request for the address", item{Recovery: true, Receipt: true}, true},
		{"an announcement", item{Until: 1}, false},
		{"a receipt", item{Receipt: true}, false},
	} {
		c.it.To = b.self.Node
		a.svc.mu.Lock()
		a.svc.leftBoxedLocked(b.self.Node, w.clock.Now().Add(time.Hour).Unix())
		got := a.svc.renewLocked(&c.it)
		a.svc.mu.Unlock()
		if got != c.want {
			t.Errorf("%s: renews %v, want %v", c.name, got, c.want)
		}
	}
}
