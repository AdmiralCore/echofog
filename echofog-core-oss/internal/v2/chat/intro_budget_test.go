package chat

import (
	"bytes"
	"testing"

	"google.golang.org/protobuf/proto"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// The largest device list leaves room in an introduction for the prekeys a device publishes, the largest anchors and the
// addresses: the introduction of an account with a long history is still taken.
func TestTheLargestDeviceListFitsAnIntroductionWithPublishedPrekeys(t *testing.T) {
	e := newKenv(t)
	p := e.w.newPeer()
	// one-time prekeys are handed out to whoever asks for a bundle; none of them gets into what is published
	for range 3 {
		raw, err := p.cr.Bundle()
		if err != nil {
			t.Fatal(err)
		}
		if b, err := objects.VerifyPrekeys(raw, p.w.clock.Now()); err != nil || len(b.OPKs()) != 1 {
			t.Fatalf("a bundle without its one-time prekey: %v", err)
		}
	}
	if n := len(p.prekeys().OPKs()); n != 0 {
		t.Fatalf("%d one-time prekeys in the published prekeys", n)
	}
	in := introOf(t, p, 5)
	in.Devices = bytes.Repeat([]byte{1}, objects.MaxDevicesEnvelope)
	in.Anchors = bytes.Repeat([]byte{2}, chatpb.MaxIntroAnchors)
	n := proto.Size(in)
	t.Logf("prekeys %d bytes, introduction %d of %d", len(in.Prekeys), n, chatpb.MaxIntro)
	if n > chatpb.MaxIntro {
		t.Fatalf("the introduction is %d bytes, the limit %d", n, chatpb.MaxIntro)
	}
}
