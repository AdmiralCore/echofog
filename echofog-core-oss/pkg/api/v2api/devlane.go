package v2api

import "github.com/echofog/echofog-core/internal/v2/node"

// DeviceLaneNS and DeviceLaneKey mark, in the store of a profile, a device that writes in its own lane
// (services.md §10.1). A device linked to an account is marked when its profile is made.
const (
	DeviceLaneNS  = "v2/app/device-lane"
	DeviceLaneKey = "on"
)

// deviceLane is the lane of this device's events: none while it has been the account's only device, and its own for
// good from the first time the list names more than one.
func deviceLane(kv node.KV, devices func() int, id [32]byte) func() []byte {
	return func() []byte {
		if devices() > 1 {
			return append([]byte(nil), id[:8]...)
		}
		return nil
	}
}
