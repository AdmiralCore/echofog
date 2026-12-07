package node

import (
	"github.com/echofog/echofog-core/internal/v2/call"
	pb "github.com/echofog/echofog-core/internal/v2/call/pb"
)

// SendCallPingForTest sends one call/2 signal to a device, as the call layer's signals go.
func SendCallPingForTest(r *Runtime, to DeviceID) error {
	return r.callSvc.Send(r.ctx, call.Peer{Device: to}, &pb.CallSignal{Action: pb.Action_ACTION_PING})
}
