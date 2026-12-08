package identity

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// DeviceListLifetime is the lifetime of a device list (objects.md §6: at most 30 days).
const DeviceListLifetime = 30 * 24 * time.Hour

// maxRevokedKeys is how many removed keys a list holds (objects.md §6).
const maxRevokedKeys = 64

// MaxDevices is the processing limit of a device list (objects.md §6).
const MaxDevices = 16

// ErrDeviceRemoved refuses to list a device the account removed.
var ErrDeviceRemoved = errors.New("identity: the device was removed from the account")

// MaxLane is the highest lane number a device list gives out (services.md §10.1).
const MaxLane = 63

// ErrLanesExhausted is a linking after the account has given out every lane number.
var ErrLanesExhausted = errors.New("identity: every device lane of the account has been given out")

// DeviceEntry is one device in a signed device list.
type DeviceEntry struct {
	// Key is the algorithm-tagged device signing key.
	Key keys.AKey
	// Added is when the account list first included the device.
	Added time.Time
	// Primary marks the device the account was created on (bit 0 of flags).
	Primary bool
	// Label is the device's name, at most 32 bytes.
	Label string
	// Lane is the number the device writes the conversation logs under (1..MaxLane); 0: none.
	Lane uint32
}

// SealDeviceList builds and signs echofog/devices/2 with the account key (objects.md §6). The
// object is verified before it is returned, so a bad entry (for example a non-Ed25519 key) is an
// error here rather than at the peer.
func (a *Account) SealDeviceList(seq, notAfter uint64, entries []DeviceEntry) ([]byte, error) {
	return a.sealDeviceList(seq, notAfter, entries, 0, nil, 0)
}

// SealDeviceListWith is SealDeviceList with the removed device keys and the number of the last reset (0: none).
func (a *Account) SealDeviceListWith(seq, notAfter uint64, entries []DeviceEntry, revoked [][]byte, reset uint64) ([]byte, error) {
	return a.sealDeviceList(seq, notAfter, entries, 0, revoked, reset)
}

// sealDeviceList is SealDeviceListWith that records lastLane, or the highest number of an entry, as the last given out.
func (a *Account) sealDeviceList(seq, notAfter uint64, entries []DeviceEntry, lastLane uint32, revoked [][]byte, reset uint64) ([]byte, error) {
	if len(entries) > MaxDevices {
		return nil, fmt.Errorf("identity: %d devices in a list of at most %d", len(entries), MaxDevices)
	}
	body := &pb.DeviceList{Devices: make([]*pb.Device, 0, len(entries)), ResetSeq: reset}
	for _, r := range revoked {
		body.Revoked = append(body.Revoked, bytes.Clone(r))
	}
	for _, e := range entries {
		var flags uint32
		if e.Primary {
			flags |= objects.DevicePrimary
		}
		body.Devices = append(body.Devices, &pb.Device{
			Key:   append([]byte(nil), e.Key...),
			Added: unix(e.Added),
			Flags: flags,
			Label: e.Label,
			Lane:  e.Lane,
		})
		lastLane = max(lastLane, e.Lane)
	}
	body.LastLane = lastLane

	var out []byte
	err := a.WithSigner(func(signer *keys.Signer) error {
		var err error
		out, err = objects.SealDeviceList(signer, seq, notAfter, body)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// NextDeviceListSeq numbers the device list a node is about to sign, after last, the number of the
// one it signed before (0: none it knows of): at least the time of issue in unix seconds, and above
// last (objects.md §6). A reader keeps the list with the highest number, so a profile restored on an
// empty directory has to be above the lost one; a count from one is not. The list is to be sealed
// with the same now: two lists of one second and one number are then the same bytes, not an
// equivocation.
func NextDeviceListSeq(last uint64, now time.Time) uint64 {
	if s := unix(now); s > last {
		return s
	}
	return last + 1
}

// SealSingleDeviceList signs the one-device list that v2.0 accounts have (objects.md §6), valid
// for DeviceListLifetime from now.
func (a *Account) SealSingleDeviceList(dev *Device, seq uint64, now time.Time) ([]byte, error) {
	return a.SealDeviceList(seq, uint64(now.Add(DeviceListLifetime).Unix()), []DeviceEntry{
		{Key: dev.Public(), Added: now, Primary: true},
	})
}

// unix converts a time to the unix seconds used on the wire; times before 1970 become 0.
func unix(t time.Time) uint64 {
	s := t.Unix()
	if s < 0 {
		return 0
	}
	return uint64(s)
}

// Role is what a device may do given the newest device list of its account that holds it (MULTIDEVICE-1): the primary
// device is the one that writes to the logs; any other listed device only reads until its owner makes it the primary one.
type Role struct {
	Listed  bool   // the list holds the device
	Primary bool   // the list marks it as the primary device
	Writer  bool   // it may write to the logs: it is the primary one, or the list names no primary at all
	Devices int    // how many devices the list holds
	Lane    uint32 // the number of this device's lane (0: none given)
	Taken   uint64 // bit n: the list gives lane n to another device
}

// DeviceRole reads the role of the device with key self from dl (nil: unknown, a lone device that writes).
func DeviceRole(dl *objects.DeviceList, self keys.AKey) Role {
	if dl == nil {
		return Role{Primary: true, Writer: true, Devices: 1}
	}
	r := Role{Devices: len(dl.Devices())}
	anyPrimary := false
	for _, d := range dl.Devices() {
		k, err := keys.Parse(d.GetKey())
		if err != nil {
			continue
		}
		p := d.GetFlags()&objects.DevicePrimary != 0
		anyPrimary = anyPrimary || p
		lane := d.GetLane()
		if lane > MaxLane {
			lane = 0
		}
		if k.Equal(self) {
			r.Listed, r.Primary, r.Lane = true, p, lane
		} else if lane != 0 {
			r.Taken |= 1 << lane
		}
	}
	r.Writer = r.Listed && (r.Primary || !anyPrimary)
	return r
}

// IssueDeviceList signs the device list that holds self beside the devices known already (known: the newest list of the
// account that this node has seen, or nil). Nothing of known is dropped but, in a full list, the oldest entry that is neither
// the primary one nor self. The first device of an account is the primary one; a later one is not, unless takeOver is set:
// then self is the only primary and the others stay listed. The number goes above that of known (and is at least the time
// of issue, so that a restored profile that knows no list still ends above the lost one). A list that already holds self in
// the role asked for is returned as it is: nothing is signed again.
func (a *Account) IssueDeviceList(known *objects.DeviceList, self *Device, now time.Time, takeOver bool) ([]byte, error) {
	return a.IssueDeviceListFor(known, self.Public(), now, takeOver)
}

// IssueDeviceListFor is IssueDeviceList for a device that is named by its key alone: the main device adds a device it is
// linking (LINK) without holding any of its secrets.
func (a *Account) IssueDeviceListFor(known *objects.DeviceList, selfKey keys.AKey, now time.Time, takeOver bool) ([]byte, error) {
	if known != nil && known.IsRevoked(selfKey) {
		return nil, ErrDeviceRemoved
	}
	self := struct{ pub keys.AKey }{selfKey}
	var entries []DeviceEntry
	haveSelf, hasPrimary := false, false
	if known != nil {
		for _, d := range known.Devices() {
			k, err := keys.Parse(d.GetKey())
			if err != nil {
				continue
			}
			e := entryOf(k, d)
			if k.Equal(self.pub) {
				haveSelf = true
			}
			entries = append(entries, e)
		}
		if haveSelf && !takeOver {
			return known.Env.Raw, nil
		}
		for _, e := range entries {
			hasPrimary = hasPrimary || e.Primary
		}
		if haveSelf {
			if r := DeviceRole(known, self.pub); takeOver && r.Primary {
				others := false
				for _, e := range entries {
					others = others || e.Primary && !e.Key.Equal(self.pub)
				}
				if !others {
					return known.Env.Raw, nil
				}
			}
		}
	}
	if takeOver {
		for i := range entries {
			entries[i].Primary = entries[i].Key.Equal(self.pub)
		}
	}
	if !haveSelf {
		entries = append(entries, DeviceEntry{Key: self.pub, Added: now, Primary: takeOver || !hasPrimary})
		if takeOver {
			for i := range entries[:len(entries)-1] {
				entries[i].Primary = false
			}
		}
	}
	for len(entries) > MaxDevices {
		drop := -1
		for i, e := range entries {
			if e.Primary || e.Key.Equal(self.pub) {
				continue
			}
			if drop < 0 || e.Added.Before(entries[drop].Added) {
				drop = i
			}
		}
		if drop < 0 {
			break
		}
		entries = append(entries[:drop], entries[drop+1:]...)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if !entries[i].Added.Equal(entries[j].Added) {
			return entries[i].Added.Before(entries[j].Added)
		}
		return string(entries[i].Key) < string(entries[j].Key)
	})
	var last, reset uint64
	var revoked [][]byte
	var lane uint32
	if known != nil {
		last, reset, revoked, lane = known.Env.Seq, known.ResetSeq(), known.Revoked(), known.Body.GetLastLane()
	}
	return a.sealDeviceList(NextDeviceListSeq(last, now), uint64(now.Add(DeviceListLifetime).Unix()), entries, lane, revoked, reset)
}

// NumberDeviceList signs known again with a lane number for every device that has none, this device (self) first, when
// known names more than one. floor is the highest number self knows to have been given out. It is what the primary device
// does; a list with nothing to number is returned as it is. Past MaxLane a device is left without one.
func (a *Account) NumberDeviceList(known *objects.DeviceList, self keys.AKey, floor uint32, now time.Time) ([]byte, error) {
	var entries []DeviceEntry
	last := max(floor, known.Body.GetLastLane())
	for _, d := range known.Devices() {
		k, err := keys.Parse(d.GetKey())
		if err != nil {
			continue
		}
		e := entryOf(k, d)
		last = max(last, e.Lane)
		entries = append(entries, e)
	}
	if len(entries) < 2 {
		return known.Env.Raw, nil
	}
	changed := false
	for _, mine := range []bool{true, false} {
		for i := range entries {
			if entries[i].Lane == 0 && entries[i].Key.Equal(self) == mine && last < MaxLane {
				last++
				entries[i].Lane, changed = last, true
			}
		}
	}
	if !changed {
		return known.Env.Raw, nil
	}
	return a.sealDeviceList(NextDeviceListSeq(known.Env.Seq, now), uint64(now.Add(DeviceListLifetime).Unix()), entries, last, known.Revoked(), known.ResetSeq())
}

// entryOf is the entry of a verified list, k its parsed key.
func entryOf(k keys.AKey, d *pb.Device) DeviceEntry {
	return DeviceEntry{Key: k, Added: time.Unix(int64(d.GetAdded()), 0), Primary: d.GetFlags()&objects.DevicePrimary != 0, Label: d.GetLabel(), Lane: d.GetLane()}
}

// RenewDeviceList signs known again with the same devices, a higher number and a new term (the list is republished when
// less than 10 days of its life remain, objects.md §6).
func (a *Account) RenewDeviceList(known *objects.DeviceList, now time.Time) ([]byte, error) {
	entries := make([]DeviceEntry, 0, len(known.Devices()))
	for _, d := range known.Devices() {
		k, err := keys.Parse(d.GetKey())
		if err != nil {
			continue
		}
		entries = append(entries, entryOf(k, d))
	}
	return a.sealDeviceList(NextDeviceListSeq(known.Env.Seq, now), uint64(now.Add(DeviceListLifetime).Unix()), entries, known.Body.GetLastLane(), known.Revoked(), known.ResetSeq())
}

// IssueDeviceListWithout signs known above its number with the devices of revoke removed for good, beside those known
// removes already, and with the later of the two resets. self is listed whatever known says (it must not be among the
// removed), and is the primary one if none is left.
func (a *Account) IssueDeviceListWithout(known *objects.DeviceList, revoke [][]byte, reset uint64, self keys.AKey, now time.Time) ([]byte, error) {
	var revoked [][]byte
	for _, r := range append(slices.Clone(known.Revoked()), revoke...) {
		if !slices.ContainsFunc(revoked, func(x []byte) bool { return bytes.Equal(x, r) }) {
			revoked = append(revoked, r)
		}
	}
	gone := func(k []byte) bool {
		return slices.ContainsFunc(revoked, func(x []byte) bool { return bytes.Equal(x, k) })
	}
	if gone(self) {
		return nil, ErrDeviceRemoved
	}
	var entries []DeviceEntry
	haveSelf, hasPrimary := false, false
	for _, d := range known.Devices() {
		k, err := keys.Parse(d.GetKey())
		if err != nil || gone(k) {
			continue
		}
		e := entryOf(k, d)
		haveSelf = haveSelf || k.Equal(self)
		hasPrimary = hasPrimary || e.Primary
		entries = append(entries, e)
	}
	if !haveSelf {
		entries = append(entries, DeviceEntry{Key: self, Added: now})
	}
	for i := range entries {
		entries[i].Primary = entries[i].Primary || !hasPrimary && entries[i].Key.Equal(self)
	}
	return a.sealDeviceList(NextDeviceListSeq(known.Env.Seq, now), uint64(now.Add(DeviceListLifetime).Unix()), entries, known.Body.GetLastLane(), revoked, max(reset, known.ResetSeq()))
}

// ResetDeviceList drafts the list of a takeover (objects.md §6): self alone, as the primary device, in the lane after the
// last one given out (floor: the highest this device knows of), and everybody known before removed. SignDeviceList puts
// the takeover into the chain.
func (a *Account) ResetDeviceList(known *objects.DeviceList, self keys.AKey, floor uint32, now time.Time) ([]byte, error) {
	var revoked [][]byte
	var last uint64
	lane := floor
	if known != nil {
		if known.IsRevoked(self) {
			return nil, ErrDeviceRemoved
		}
		last, revoked = known.Env.Seq, slices.Clone(known.Revoked())
		lane = max(lane, known.Body.GetLastLane())
		for _, d := range known.Devices() {
			lane = max(lane, d.GetLane())
			if !bytes.Equal(d.GetKey(), self) {
				revoked = append(revoked, d.GetKey())
			}
		}
	}
	if n := len(revoked) - maxRevokedKeys; n > 0 { // readers keep what they have seen: a full list does not stop a takeover
		revoked = revoked[n:]
	}
	entry := DeviceEntry{Key: self, Added: now, Primary: true}
	if lane > 0 {
		if lane >= MaxLane {
			return nil, ErrLanesExhausted
		}
		lane++
		entry.Lane = lane
	}
	seq := NextDeviceListSeq(last, now)
	return a.sealDeviceList(seq, uint64(now.Add(DeviceListLifetime).Unix()), []DeviceEntry{entry}, lane, revoked, seq)
}
