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
	in := introOf(t, p, 5)
	in.Devices = bytes.Repeat([]byte{1}, objects.MaxDevicesEnvelope)
	in.Anchors = bytes.Repeat([]byte{2}, chatpb.MaxIntroAnchors)
	n := proto.Size(in)
	t.Logf("prekeys %d bytes, introduction %d of %d", len(in.Prekeys), n, chatpb.MaxIntro)
	if n > chatpb.MaxIntro {
		t.Fatalf("the introduction is %d bytes, the limit %d", n, chatpb.MaxIntro)
	}
}
