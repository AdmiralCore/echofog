package relay

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// What R forwards to a node it offers to that node's carrier (mediaFloor), as many bytes as it sends
// (the cid and the sealed datagram), and nothing for a datagram it drops.
func TestRelayOffersWhatItForwardsToTheReceiver(t *testing.T) {
	w := newWorld(t, ServerConfig{})
	a, b, c := w.join(newTNode(t), "10.0.0.1", true), w.join(newTNode(t), "10.0.0.2", true), w.join(newTNode(t), "10.0.0.3", true)
	da, err := dialDG(w, a, b)
	if err != nil {
		t.Fatal(err)
	}
	in := <-b.in
	msg := []byte("media-datagram")
	if err := da.Send(msg); err != nil {
		t.Fatal(err)
	}
	if _, err := in.Datagram.Receive(w.ctx, nil); err != nil {
		t.Fatal(err)
	}
	want := int64(len(msg) + len(frame.AppendVarint(nil, da.CID())))
	if got := b.offered.Load(); got != want {
		t.Fatalf("offered to B %d, want %d", got, want)
	}
	if a.offered.Load() != 0 || c.offered.Load() != 0 {
		t.Fatalf("offered to the sender %d / a bystander %d, want 0", a.offered.Load(), c.offered.Load())
	}
}
