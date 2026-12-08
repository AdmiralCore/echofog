package sigbridge

import (
	"testing"
	"time"

	pb "github.com/echofog/echofog-core/internal/v2/call/pb"
)

// A forwarded signal is signed by its originator and may be passed on by anybody, who could keep it and play it
// back much later; the replay window holds 30 s only. A signal signed long before now is not taken
// (CALL-REPLAY-1).
func TestAnOldForwardedSignalIsNotTaken(t *testing.T) {
	r := newRig(t, false)
	at := func(d time.Duration, id uint64) *pb.CallSignal {
		return &pb.CallSignal{Action: pb.Action_ACTION_TREE_MANIFEST, CallId: "c1", Sender: idb(pid(2)), MsgId: id, Epoch: 1,
			Timestamp: r.now.Add(d).UnixMilli(),
			Payload:   &pb.CallSignal_TreeManifest{TreeManifest: &pb.TreeManifest{CallId: "c1", Epoch: 1, Coordinator: idb(pid(2))}}}
	}
	for _, d := range []time.Duration{-11 * time.Minute, 11 * time.Minute} {
		r.inbound(t, pid(3), at(d, uint64(100+d/time.Minute+20)))
		if _, ok := r.take(t); ok {
			t.Fatalf("a signal signed %v from now was delivered", d)
		}
	}
	r.inbound(t, pid(3), at(-time.Minute, 5))
	if _, ok := r.take(t); !ok {
		t.Fatal("a signal a minute old was not delivered")
	}
}
