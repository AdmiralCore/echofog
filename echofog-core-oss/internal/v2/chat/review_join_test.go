package chat

import (
	"bytes"
	"testing"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// A link names a queue that whoever made it chose (a contact link, or an admission pointer of a group
// link): it does not move the letters of a device that has introduced itself.
func TestALinkDoesNotMoveADeviceThatSpoke(t *testing.T) {
	w := newWorld(t)
	b := w.newPeer()
	e := &kenv{w: w, bundleN: map[[32]byte]int{}, live: map[[32]byte]bool{}, books: map[[32]byte]*objects.CardBook{},
		kvs: map[[32]byte]*memKV{}, dirs: map[[32]byte]*KnownDir{}, dhtDown: true}
	self := [32]byte{0xa}
	in := introOf(t, b, 5)
	if err := e.dirFor(self).Offer(b.self.Node, in); err != nil {
		t.Fatal(err)
	}
	link := &chatpb.LinkIntro{Devices: in.Devices, Prekeys: in.Prekeys, Anchors: in.Anchors,
		Queue: &chatpb.QueueRef{Anchor: in.Private.Anchor, Queue: bytes.Repeat([]byte{9}, 16),
			Role: chatpb.QueueRole_QUEUE_ROLE_LINK, NotAfter: in.Private.NotAfter}}
	if err := e.dirFor(self).OfferLink(b.self.Node, link); err != nil {
		t.Fatal(err)
	}
	held := func(when string) {
		got, ok := e.dirFor(self).IntroducedBy(b.self.Node, b.self.Device)
		if !ok || got.Private.GetQueue()[0] != 1 {
			t.Fatalf("%s: queue %v (held %v), want the one the device named", when, got.Private.GetQueue(), ok)
		}
	}
	held("after the link")
	e.restart(self)
	held("after a restart")
}
