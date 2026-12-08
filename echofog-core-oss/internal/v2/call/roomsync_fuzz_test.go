package call

import (
	"testing"

	pb "github.com/echofog/echofog-core/internal/v2/call/pb"
	"google.golang.org/protobuf/proto"
)

// FuzzParseRoomSync: room_sync carries the manifests of a room's trees and streams. Parsing a signal
// whose payload is room_sync must not panic, whatever its parts hold.
func FuzzParseRoomSync(f *testing.F) {
	signer := testSigner(f, 9)
	m := testPayload(ActionRoomSync)
	m.Sender = deviceBytes(signer.Public())
	if raw, err := Encode(m, signer.Public(), signFn(signer)); err == nil {
		f.Add(raw)
	}
	if raw, err := proto.Marshal(&pb.CallSignal{Action: ActionRoomSync, Payload: &pb.CallSignal_RoomSync{RoomSync: &pb.RoomSync{}}}); err == nil {
		f.Add(raw)
	}
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		s, err := Parse(b)
		if err != nil {
			return
		}
		_ = s.Verify([32]byte{})
	})
}
