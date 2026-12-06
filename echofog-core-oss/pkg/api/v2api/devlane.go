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
// The number the list gives the device counts. Without one the device goes on with the number it had, unless the list
// has given that to another; a device that is one of several and has none does not write, and never in lane 0.
func deviceLane(kv node.KV, role func() identity.Role) func() ([]byte, bool) {
	return func() ([]byte, bool) {
		r := role()
		var had byte
		kept, err := kv.Get([]byte(DeviceLaneKey))
		several := err == nil && len(kept) == 1
		if several {
			had = kept[0]
		}
		n := byte(r.Lane)
		if n == 0 && had != 0 && r.Taken&(1<<had) == 0 {
			n = had
		}
		if !several && n == 0 && r.Devices <= 1 {
			return nil, r.Writer || r.Listed // the account's only device
		}
		if !several || had != n {
			_ = kv.Put([]byte(DeviceLaneKey), []byte{n}) // a failed write is made again at the next one
		}
		listed := r.Writer || r.Listed
		if n == 0 || !listed {
			return nil, false
		}
		return []byte{n}, true
	}
}
