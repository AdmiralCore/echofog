package v2api

import (
	"sync/atomic"

	"github.com/echofog/echofog-core/internal/v2/node"
)

// DeviceLaneNS and DeviceLaneKey mark, in the store of a profile, a device that writes in its own lane
// (services.md §10.1). A device linked to an account is marked when its profile is made.
const (
	DeviceLaneNS  = "v2/app/device-lane"
	DeviceLaneKey = "on"
)

// deviceLane is the lane of this device's events: none while it has been the account's only device, and its own for
// good from the first time the list names more than one.
func deviceLane(kv node.KV, devices func() int, id [32]byte) func() []byte {
	var on atomic.Bool
	return func() []byte {
		if !on.Load() {
			if _, err := kv.Get([]byte(DeviceLaneKey)); err != nil {
				if devices() <= 1 {
					return nil
				}
				_ = kv.Put([]byte(DeviceLaneKey), []byte{1}) // a failed write leaves it to the list again after a restart
			}
			on.Store(true)
		}
		return append([]byte(nil), id[:8]...)
	}
}
