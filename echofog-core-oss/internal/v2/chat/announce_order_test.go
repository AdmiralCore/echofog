package chat

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mailbox"
)

type keepDepositor struct {
	queues [][16]byte
	envs   [][]byte
}

func (d *keepDepositor) Deposit(_ context.Context, _ [32]byte, t mailbox.Target, env []byte) (uint32, error) {
	d.queues, d.envs = append(d.queues, [16]byte(t.Queue)), append(d.envs, env)
	return mailbox.StatusStored, nil
}

type requestWorld struct {
	w                *world
	a, b             *peer
	dir              MailDirectory
	box              *keepDepositor
	contact, blocked bool
}

// a writes to b, who has not taken a as a contact yet, and announces its queue once.
func newRequest(t *testing.T) *requestWorld {
	r := &requestWorld{w: newWorld(t), dir: NewMemMailDirectory(), box: &keepDepositor{}}
	r.w.tune = func(c *ServiceConfig) {
		self := c.Self.Node
		c.MailDir = r.dir
		c.Mail = &MailboxMail{Sender: r.box, Dir: r.dir, Now: r.w.clock.Now, Via: func() [][32]byte { return [][32]byte{{1}} },
			HS: func([32]byte, []byte) ([]byte, error) { return make([]byte, 32), nil }}
		isA := func() bool { return r.a != nil && self == r.a.self.Node }
		c.IsContact = func([32]byte) bool { return isA() || r.contact }
		c.IsBlocked = func([32]byte) bool { return !isA() && r.blocked }
	}
	r.a = r.w.newPeer()
	r.b = r.w.newPeer()
	r.w.send(r.a, r.b, "may I")
	r.w.tick(r.a)
	_ = r.a.svc.AnnounceQueue(r.b.self.Node, mailbox.QueueRef{Relay: [32]byte{7}, Queue: [16]byte{8}, Expires: r.w.clock.Now().Add(9 * 24 * time.Hour)}, nil)
	r.w.tick(r.a)
	if _, ok := r.dir.Get(r.a.self.Node); ok {
		t.Fatal("the queue of somebody who is not a contact is in use")
	}
	return r
}

// The request is taken after the announcement: a letter for a, who is away by then, goes to the queue and arrives.
func TestAQueueAnnouncedInARequestServesAfterItIsTaken(t *testing.T) {
	r := newRequest(t)
	r.contact = true
	r.w.down[r.a.self.Device] = true
	r.w.send(r.b, r.a, "yes")
	for i := 0; i < 5; i++ {
		r.w.tick(r.b)
		r.w.clock.Add(20 * time.Second)
	}
	for i, q := range r.box.queues {
		if q == ([16]byte{8}) {
			r.a.svc.Receive(context.Background(), r.box.envs[i])
		}
	}
	if has(r.a, "yes") != 1 {
		t.Fatalf("the letter did not arrive through the queue: %v", r.a.texts())
	}
}

// Blocked after the announcement: it is dropped, and unblocking and adding later does not bring it back.
func TestAQueueOfARequestThatIsBlockedIsDropped(t *testing.T) {
	r := newRequest(t)
	r.blocked = true
	r.w.tick(r.b)
	r.blocked, r.contact = false, true
	r.w.tick(r.b)
	if _, ok := r.dir.Get(r.a.self.Node); ok {
		t.Fatal("the queue of a blocked request came back")
	}
}

// The queue of a request serves the announcing device too, and only once the request is taken.
func TestAQueueOfARequestServesTheDeviceAfterItIsTaken(t *testing.T) {
	r := newRequest(t)
	dk := MailDeviceKey(r.a.self.Node, r.a.self.Device)
	if _, ok := r.dir.Get(dk); ok {
		t.Fatal("the device queue of somebody who is not a contact is in use")
	}
	r.contact = true
	r.w.tick(r.b)
	if got, ok := r.dir.Get(dk); !ok || got.Queue != ([16]byte{8}) {
		t.Fatalf("no queue of the device after the request was taken: %v %v", ok, got.Queue)
	}
}
