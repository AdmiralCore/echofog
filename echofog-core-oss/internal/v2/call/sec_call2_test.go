package call

import (
	"context"
	"errors"
	"testing"

	pb "github.com/echofog/echofog-core/internal/v2/call/pb"
)

// SEC-CALL-2, services.md §9.1: "msg_id = 0 is invalid: a signal that carries it is dropped, not deduplicated".
// A signal with msg_id 0 escaped the replay window (duplicate() never records it), so a recorded copy could be
// replayed at will; it must not be delivered at all.
func TestSignalWithMsgIDZeroIsDropped(t *testing.T) {
	local := testSigner(t, 40)
	remote := testSigner(t, 41)
	got := make(chan *pb.CallSignal, 4)
	b := newCallService(t, Config{
		Origin: local.Public(), Sign: signFn(local),
		OnSignal: func(_ context.Context, _ Peer, m *pb.CallSignal, _ []byte) { got <- m },
	})
	peer := Peer{Device: deviceID(remote.Public())}
	m := testPayload(ActionNack)
	m.Sender = deviceBytes(remote.Public())
	m.MsgId = 0
	raw, err := Encode(m, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := b.Process(context.Background(), peer, raw); !errors.Is(err, ErrMalformed) {
			t.Fatalf("copy %d: %v, want ErrMalformed", i, err)
		}
	}
	if len(got) != 0 {
		t.Fatalf("delivered %d signals with msg_id 0, want none", len(got))
	}
	// the same signal with an id is delivered: the path is open, it is the id that closed it
	m.MsgId = 9
	if raw, err = Encode(m, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.Process(context.Background(), peer, raw); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("delivered %d signals, want 1", len(got))
	}
}
