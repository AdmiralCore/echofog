package node

import (
	"context"
	"time"
)

// DirectAsksForTest is how many circuits this node opened for the exchange of addresses alone.
func (r *Runtime) DirectAsksForTest() int { return int(r.relayc.directAsks.Load()) }

// RebindForTest repairs the circuit of the session with a device, as after a loss.
func (r *Runtime) RebindForTest(peer DeviceID) error {
	est := r.liveMainSession(peer)
	if est == nil {
		return ErrNoSession
	}
	ctx, cancel := context.WithTimeout(r.ctx, 20*time.Second)
	defer cancel()
	return r.replaceCircuit(ctx, est)
}

// HasPassOfForTest says whether the device gave this node a pass of its own.
func (r *Runtime) HasPassOfForTest(peer DeviceID) bool {
	secret, space, shared := r.dialSecret([32]byte(peer))
	return secret != nil && !space && !shared
}
