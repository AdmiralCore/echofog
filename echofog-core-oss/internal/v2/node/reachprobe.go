package node

import (
	"context"
	"errors"
	"net/netip"
)

// ErrNotReached: the anchor asked says it cannot reach the address.
var ErrNotReached = errors.New("node: the node is not reached from outside")

// ProbeReach asks the anchor to dial this node back at addr.
func (r *Runtime) ProbeReach(context.Context, DeviceID, netip.AddrPort, DialOpt) error {
	return errors.New("node: not written")
}
