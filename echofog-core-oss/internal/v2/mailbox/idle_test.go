package mailbox_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// A stream with a long poll being answered is not idle; one with no request is, and is closed.
func TestAStreamWithAPollInProgressIsNotIdle(t *testing.T) {
	defer mailbox.SetStreamIdle(700 * time.Millisecond)()
	q := newCarrierQueue()
	m := newNode(t, node.Profile{Platform: node.PlatformServer, Roles: []node.Role{node.RoleMailbox}}, []carrier.Listener{q})
	c := newNode(t, node.Profile{Platform: node.PlatformDesktop}, nil)
	registerClient(t, c)
	m.start(t)
	c.start(t)
	peer, st := openMailbox(t, c, m, q)
	defer st.Close()

	queue := bytes.Repeat([]byte{0x92}, mailbox.QueueSize)
	auth := authSigner(t)
	send(t, st, mailbox.FrameQueueCreate, mailbox.QueueCreate{Req: 1, Queue: queue, AuthKey: auth.Public()}.Append(nil))
	if typ, _ := recv(t, st); typ != mailbox.FrameQueueOK {
		t.Fatalf("queue create answer 0x%x", typ)
	}
	send(t, st, mailbox.FrameFetch, mailbox.Fetch{
		Req: 2, Queue: queue, Max: 10, Wait: 3,
		Auth: auth.Sign(mailbox.AuthInput(mailbox.OpFetch, peer.SID, queue, 2)),
	}.Append(nil))
	if typ, _ := recv(t, st); typ != mailbox.FrameItems {
		t.Fatalf("the poll was not answered: 0x%x", typ)
	}
	_ = st.SetReadDeadline(time.Now().Add(5 * time.Second))
	started := time.Now()
	_, err := st.ReadFrame()
	idle := time.Since(started)
	if err == nil || idle > 4*time.Second {
		t.Fatalf("an idle stream is still open after %v: %v", idle, err)
	}
	// the whole limit counts from the answer: the next request has its time
	if idle < 600*time.Millisecond {
		t.Fatalf("closed %v after the poll was answered", idle)
	}
}
