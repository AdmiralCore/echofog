package node

// Which list of its own account a device takes (objects.md §6). Every device holds the account key, so the signature of
// the account says nothing about who of them signed; the list names the device that did and carries its signature.

import (
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// keptList is the list a device keeps, whether its term has run out or not; nil: none of this account.
func keptList(raw []byte, self [32]byte) *objects.DeviceList {
	if raw == nil {
		return nil
	}
	dl, err := objects.VerifyKeptDeviceList(raw)
	if err != nil || dl.NodeID != self {
		return nil
	}
	return dl
}

// takes reports whether next may replace have, the list the device me holds.
//
// A removed device is never heard. A list that changes which devices there are, or removes some, is taken from the main
// device of have; a reset is taken from any device: the owner of the phrase takes the account back. Among the same
// devices the main one may be changed by one of them, and anybody may sign the list again. A device that is alone in its
// own list and never removed anybody has nothing to hold a list against.
func (m *membership) takes(have, next *objects.DeviceList, me keys.AKey) bool {
	by := next.By()
	if by != nil && (have.IsRevoked(by) || holds(m.Revoked, by)) {
		return false
	}
	if len(have.Devices()) == 1 && have.Contains(me) && len(have.Revoked()) == 0 && have.ResetSeq() == 0 {
		return true
	}
	was, is := deviceSet(have), deviceSet(next)
	if len(was) == len(is) && len(have.Revoked()) == len(next.Revoked()) && have.ResetSeq() == next.ResetSeq() &&
		sameKeys(was, is) && !slices.ContainsFunc(next.Revoked(), func(k []byte) bool { return !have.IsRevoked(k) }) {
		if sameMain(was, is) {
			return true
		}
		return by != nil && have.Contains(by)
	}
	if by == nil {
		return false
	}
	return next.ResetSeq() > have.ResetSeq() || was[string(by)]
}

// deviceSet is the devices of a list by key; the value says which is the main one.
func deviceSet(dl *objects.DeviceList) map[string]bool {
	out := map[string]bool{}
	for _, d := range dl.Devices() {
		out[string(d.GetKey())] = d.GetFlags()&objects.DevicePrimary != 0
	}
	return out
}

func sameKeys(a, b map[string]bool) bool {
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}

func sameMain(a, b map[string]bool) bool {
	for k, main := range a {
		if b[k] != main {
			return false
		}
	}
	return true
}

// outbid signs raw again above the number of a list that was not taken, so that the directory and the contacts are not
// left with that one. A device that is not in raw signs nothing.
func outbid(raw []byte, refused uint64, account *identity.Account, device *identity.Device, now time.Time) ([]byte, error) {
	dl, err := objects.VerifyKeptDeviceList(raw)
	if err != nil || dl.Env.Seq > refused || !dl.Contains(device.Public()) {
		return raw, err
	}
	if raw, err = account.RenewDeviceListAbove(dl, refused, now); err != nil {
		return nil, err
	}
	return account.CountersignDeviceList(raw, device)
}
