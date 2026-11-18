package node

import (
	"testing"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/v2/call/callnet"
)

type floorCalls struct {
	v2Calls
	floor int
}

func (f floorCalls) DatagramFloor() int { return f.floor }

// A capture sizes its packets to the datagram floor of the paths the call sends on now, not to the
// 1232 constant: on a noise3 path (about 1060) a unit sized for 1232 would be cut in two.
func TestCaptureBudgetFollowsTheDatagramFloorOfThePaths(t *testing.T) {
	id := "stream-1"
	wide := (&v2CallBackend{calls: floorCalls{floor: callnet.MaxDatagram}}).CaptureRTPBudget(id)
	narrow := (&v2CallBackend{calls: floorCalls{floor: 1060}}).CaptureRTPBudget(id)
	if wide != media.VideoUnitBudgetFor(len(id), callnet.MaxDatagram) {
		t.Fatalf("budget on a 1232 floor = %d", wide)
	}
	if narrow != wide-(callnet.MaxDatagram-1060) {
		t.Fatalf("budget on a 1060 floor = %d, want %d", narrow, wide-(callnet.MaxDatagram-1060))
	}
}
