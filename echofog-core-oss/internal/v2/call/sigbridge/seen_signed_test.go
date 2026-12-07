package sigbridge

import (
	"testing"
	"time"

	pb "github.com/echofog/echofog-core/internal/v2/call/pb"
)

// A forwarded signal played back while its time still holds is taken once: the bridge remembers what it has seen for
// as long as the signal would be taken (CALL-REPLAY-1).
func TestAForwardedSignalIsTakenOnce(t *testing.T) {
	r := newRig(t, false)
	signed := r.now.UnixMilli()
	manifest := func(id uint64) *pb.CallSignal {
		return &pb.CallSignal{Action: pb.Action_ACTION_TREE_MANIFEST, CallId: "c1", Sender: idb(pid(2)), MsgId: id, Epoch: 1,
			Timestamp: signed,
			Payload:   &pb.CallSignal_TreeManifest{TreeManifest: &pb.TreeManifest{CallId: "c1", Epoch: 1, Coordinator: idb(pid(2))}}}
	}
	r.inbound(t, pid(3), manifest(1))
	if _, ok := r.take(t); !ok {
		t.Fatal("the first copy was not delivered")
	}
	r.now = r.now.Add(5 * time.Minute)
	r.inbound(t, pid(4), manifest(1))
	if d, ok := r.take(t); ok {
		t.Fatalf("a signal played back five minutes later was delivered: %+v", d)
	}
	r.inbound(t, pid(3), manifest(2))
	if _, ok := r.take(t); !ok {
		t.Fatal("another signal was not delivered")
	}
}

// The memory of seen signals has a bound: the oldest make room.
func TestTheSeenSignalsAreBounded(t *testing.T) {
	b := New(Config{Now: func() time.Time { return time.UnixMilli(rigNow) }})
	first := &pb.CallSignal{CallId: "c1", MsgId: 1, Timestamp: rigNow}
	if b.replayed(first) {
		t.Fatal("new, yet said to be seen")
	}
	if !b.replayed(first) {
		t.Fatal("seen, yet said to be new")
	}
	for i := 0; i < maxSeen; i++ {
		b.replayed(&pb.CallSignal{CallId: "c1", MsgId: uint64(i + 2), Timestamp: rigNow})
	}
	if len(b.seen) > maxSeen || len(b.seenOrder) > maxSeen {
		t.Fatalf("%d and %d kept, the bound is %d", len(b.seen), len(b.seenOrder), maxSeen)
	}
	if b.replayed(first) {
		t.Fatal("the oldest did not make room")
	}
}
