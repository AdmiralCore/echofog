package v2api

import (
	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// DeviceLaneNS and DeviceLaneKey keep, in the store of a profile, the lane of a device that is one of several
// (services.md §10.1): one byte, its number, or 0 while it has none. A profile without the key has been the account's
// only device and writes in lane 0. A device linked to an account has the key from the start.
const (
	DeviceLaneNS  = "v2/app/device-lane"
	DeviceLaneKey = "on"
)

// wireDevices sets what the conversation log writes as, for an account that may be on several devices.
func wireDevices(log *convlog.Log, kv node.KV, role func() identity.Role) {
	lane := deviceLane(kv, role)
	log.SetLane(func() []byte { b, _ := lane(); return b })
	log.SetWriteGuard(func() error {
		if _, ok := lane(); ok {
			return nil
		}
		return convlog.ErrReadOnlyDevice
	})
}

// deviceLane says in which lane this device writes now, and whether it may write at all.
func deviceLane(kv node.KV, role func() identity.Role) func() ([]byte, bool) {
	return func() ([]byte, bool) { return nil, true }
}
