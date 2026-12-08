package node_test

import (
	"bytes"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// The introduction behind an admission pointer lists anchors of its author's choosing. Writing into the
// queue goes to the anchor of the pointer only: no other address named there is dialed.
func TestNoAddressOfAnAdmissionIntroductionIsDialed(t *testing.T) {
	w := newMailboxWorld(t)
	b := chatOn(t, w, w.f, w.qM)
	dialed := make(chan string, 8)
	node.SetAnchorDialHook(b.rt, func(to node.BootstrapTarget) node.DialOpt {
		dialed <- to.Addr.GetHost()
		return node.DialOpt{}
	})
	listed, other := [32]byte{1}, [32]byte{2}
	queue := bytes.Repeat([]byte{7}, 16)
	if err := node.MarkAdmit(b.rt, queue, listed); err != nil {
		t.Fatal(err)
	}
	at := func(n [32]byte) objects.Anchor {
		a := objects.Anchor{Node: n, Operator: objects.OperatorOurs, Addrs: []*pb.Addr{{Suite: 1, Host: "127.0.0.1", Port: 9, Mask: 1}}}
		a.HS[0], a.MaskKey[0] = 8, 9
		return a
	}
	got := node.TargetsOf(b.rt, &chatpb.QueueRef{Anchor: listed[:], Queue: queue,
		NotAfter: uint64(time.Now().Add(time.Hour).Unix())}, []objects.Anchor{at(other), at(listed)})
	if len(got) != 1 || got[0].Relay != listed {
		t.Fatalf("targets %v, want the anchor of the pointer only", got)
	}
	select {
	case h := <-dialed:
		t.Fatalf("an address of the introduction was dialed: %s", h)
	case <-time.After(time.Second):
	}
}
