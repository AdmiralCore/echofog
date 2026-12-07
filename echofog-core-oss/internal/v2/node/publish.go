package node

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// PublishNamespace is the store namespace of the node's own publication state (AD13): the issued
// device list under the key "devices".
const PublishNamespace = "v2/publish"

const devicesKey = DeviceListKey

// DeviceListKey is the record of the signed device list in the store of PublishNamespace.
const DeviceListKey = "devices"

// deviceListRenewBefore is how long before the end of its lifetime the device list is issued
// again (objects.md §6: republished when less than 10 days remain).
const deviceListRenewBefore = 10 * 24 * time.Hour

// ErrNotListed is PublishOwn on a node without a public listing (see listed).
var ErrNotListed = errors.New("node: the node is not publicly listed, nothing of it goes into the DHT")

// ErrNotOwnRecord is a record PublishOwn refuses: not signed by this node's device (or, for
// devices/2, by its account) or not one of the labels a node publishes about itself.
var ErrNotOwnRecord = errors.New("node: not an own record that a node publishes")

// ownDevices keeps the issued device list in memory and in the store.
type ownDevices struct {
	mu  sync.Mutex
	raw []byte
}

// PublishOwn registers an own object for storing in the DHT and for republication: the single
// helper for card/2, devices/2, prekeys/2 and mailbox-hint/2 (T4.2b). Anything else, anything
// signed by another key and any card that is not public is refused, so a service cannot put a
// peer card (it carries the noise3 masking keys) or somebody else's record into the DHT.
func (r *Runtime) PublishOwn(raw []byte) error {
	if !r.listed() {
		return ErrNotListed
	}
	env, err := objects.Verify(raw, r.carrierClock.Now())
	if err != nil {
		return fmt.Errorf("%w: %v", ErrNotOwnRecord, err)
	}
	switch env.Label {
	case objects.LabelCard, objects.LabelPrekeys, objects.LabelMailboxHint:
		if env.SignerID() != [32]byte(r.identity.DeviceID) {
			return ErrNotOwnRecord
		}
	case objects.LabelDevices:
		if env.SignerID() != [32]byte(r.identity.NodeID) {
			return ErrNotOwnRecord
		}
	default:
		return ErrNotOwnRecord
	}
	cl := r.DHT()
	if cl == nil {
		return errors.New("node: the DHT client is not running")
	}
	return cl.Publish(raw)
}

// currentDeviceList returns the account's device list for the DHT and the cards. It is never signed over the devices of
// others (MULTIDEVICE-1): the newest list this node knows of the account (its kept one, or one the card book learned) is
// read first, and this device is added to it; a list that holds the device already is used as it is, and signed again
// with the same devices only when less than 10 days of its life remain. The number goes above that of the list read
// (identity.IssueDeviceList), so a second device with the same phrase neither replaces the first nor goes unseen.
func (r *Runtime) currentDeviceList(now time.Time) ([]byte, error) {
	d := &r.devList
	d.mu.Lock()
	defer d.mu.Unlock()
	return r.deviceListLocked(now, false)
}

func (r *Runtime) deviceListLocked(now time.Time, takeOver bool) ([]byte, error) {
	d := &r.devList
	var kv KV
	if r.cfg.Store != nil {
		kv = r.cfg.Store.Store(PublishNamespace)
	}
	if d.raw == nil && kv != nil {
		if b, err := kv.Get([]byte(devicesKey)); err == nil {
			d.raw = b
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}
	self := [32]byte(r.identity.NodeID)
	var known *objects.DeviceList
	if d.raw != nil {
		if dl, err := objects.VerifyDeviceList(d.raw, now); err == nil && dl.NodeID == self {
			known = dl
		}
	}
	if r.cardBook != nil {
		if bl := r.cardBook.DeviceList(self); bl != nil && (known == nil || bl.Env.Seq > known.Env.Seq) {
			if dl, err := objects.VerifyDeviceList(bl.Env.Raw, now); err == nil {
				known = dl
			}
		}
	}
	me := r.cfg.Device.Public()
	m, err := readMembership(kv)
	if err != nil {
		return nil, err
	}
	changed := false
	if d.raw != nil { // what a profile from before the record was listed with
		if dl, err := objects.VerifyDeviceList(d.raw, now); err == nil && dl.NodeID == self {
			changed = m.note(dl, me)
		}
	}
	changed = m.note(known, me) || changed
	raw, err := m.signed(known, d.raw, linkedCopy(kv), r.cfg.Account, r.cfg.Device, now, takeOver, lastLane(kv))
	if err != nil {
		return nil, err
	}
	if err := keepLastLane(kv, raw, now); err != nil {
		return nil, err
	}
	if !bytes.Equal(raw, d.raw) {
		if err := r.keepDeviceList(raw, now); err != nil {
			return nil, err
		}
	}
	if dl, err := objects.VerifyDeviceList(raw, now); err == nil {
		changed = m.note(dl, me) || changed
	}
	if changed {
		if err := writeMembership(kv, m); err != nil {
			return nil, err
		}
	}
	return raw, nil
}

// keepDeviceList writes raw down as the list of this device and hands it to the card book. r.devList.mu is held.
func (r *Runtime) keepDeviceList(raw []byte, now time.Time) error {
	if kv := r.publishKV(); kv != nil {
		if err := kv.Put([]byte(devicesKey), raw); err != nil {
			return err
		}
	}
	r.devList.raw = raw
	if r.cardBook != nil {
		if dl, err := objects.VerifyDeviceList(raw, now); err == nil {
			_ = r.cardBook.AddDeviceList(dl)
		}
	}
	return nil
}

// DeviceRole is what this device may do with the account (identity.Role): the primary device writes to the logs, a
// second one with the same phrase only reads until it is made the primary one.
func (r *Runtime) DeviceRole() identity.Role {
	now := r.clock.Now()
	raw, err := r.currentDeviceList(now)
	if err != nil {
		return identity.Role{Primary: true, Writer: true, Listed: true, Devices: 1}
	}
	dl, err := objects.VerifyDeviceList(raw, now)
	if err != nil {
		return identity.Role{Primary: true, Writer: true, Listed: true, Devices: 1}
	}
	role := identity.DeviceRole(dl, r.cfg.Device.Public())
	if m, err := readMembership(r.publishKV()); err == nil && m.Gone {
		role.Listed, role.Primary, role.Writer = false, false, false
	}
	return role
}

// MakeDevicePrimary signs the device list anew with this device as the only primary one; the others stay listed.
//
// It refuses (ErrNotCaughtUp) while another device holds the primary role and this one cannot show that its copy of the log
// has reached the head of that device: two devices that wrote under one account key would make two events of one
// (author, seq). Nothing tells the head of another device before the sync of MULTIDEVICE-SPEC-1 steps 4–5, so until a check is
// set (SetCaughtUpCheck) the switch is refused whenever the list names another primary device.
func (r *Runtime) MakeDevicePrimary() error {
	if r.Revoked() {
		return ErrRevoked
	}
	if role := r.DeviceRole(); role.Devices > 1 && !role.Primary {
		if f := r.caughtUp.Load(); f == nil || !(*f)() {
			return ErrNotCaughtUp
		}
	}
	d := &r.devList
	d.mu.Lock()
	_, err := r.deviceListLocked(r.clock.Now(), true)
	d.mu.Unlock()
	if err != nil {
		return err
	}
	if cl := r.DHT(); cl != nil && r.listed() {
		cl.PublishNow()
	}
	return nil
}

// AdoptOwnDeviceList fetches the account's list from the DHT (another device of the account may have published a newer
// one) and hands it to the card book, then issues this device's own list over it. It reports whether the list changed.
func (r *Runtime) AdoptOwnDeviceList(ctx context.Context) (bool, error) {
	cl := r.DHT()
	if cl == nil || r.cardBook == nil {
		return false, errors.New("node: the DHT client is not running")
	}
	env, err := cl.Get(ctx, objects.LabelDevices, [32]byte(r.identity.NodeID))
	if err != nil {
		return false, err
	}
	now := r.clock.Now()
	dl, err := objects.VerifyDeviceList(env.Raw, now)
	if err != nil || dl.NodeID != [32]byte(r.identity.NodeID) {
		return false, errors.New("node: not a list of this account")
	}
	d := &r.devList
	d.mu.Lock()
	before := d.raw
	err = r.cardBook.AddDeviceList(dl)
	raw, ierr := r.deviceListLocked(now, false)
	d.mu.Unlock()
	if err != nil && !errors.Is(err, objects.ErrEquivocation) {
		return false, err
	}
	if ierr != nil {
		return false, ierr
	}
	changed := !bytes.Equal(before, raw)
	if changed && r.listed() {
		cl.PublishNow()
	}
	return changed, nil
}

// listed reports whether the node has a public listing: a visible node with a public card.
// dht.md §7: records of hidden or unlisted nodes are never published; that includes the device
// list, which would tie the node ID to the device key, and the hints of a node nobody may find.
// Hidden and anonymous nodes and a visible node without a camouflaged listener (D37) are not
// listed. Visibility is read from the card builder each time, so a change takes effect at once.
func (r *Runtime) listed() bool {
	if r.cfg.Cards.Visibility() != cards.Visible {
		return false
	}
	_, ok := r.cards.Own(objects.ScopePublic)
	return ok
}

// chooseDeviceList is the list a device hands out given the newest list of its account it knows (nil: none): that list
// itself while it holds the device and has time left, signed again with the same devices when it is about to end, and
// otherwise (or when the device takes over as the primary one) a list that holds the device beside the others.
// The primary device also numbers the lanes of the devices that have none (identity.NumberDeviceList); floor is the
// highest number it has seen given out.
func chooseDeviceList(known *objects.DeviceList, account *identity.Account, device *identity.Device, now time.Time, takeOver bool, floor uint32) ([]byte, error) {
	raw, err := signedDeviceList(known, account, device, now, takeOver)
	if err != nil {
		return nil, err
	}
	dl, err := objects.VerifyDeviceList(raw, now)
	if err != nil || !identity.DeviceRole(dl, device.Public()).Primary {
		return raw, nil
	}
	return account.NumberDeviceList(dl, device.Public(), floor, now)
}

// lastLaneKey keeps the highest lane number seen given out: a list that expired, and is signed anew, does not hold it.
const lastLaneKey = "devices-last-lane"

func lastLane(kv KV) uint32 {
	if kv != nil {
		if b, err := kv.Get([]byte(lastLaneKey)); err == nil && len(b) == 1 {
			return uint32(b[0])
		}
	}
	return 0
}

func keepLastLane(kv KV, raw []byte, now time.Time) error {
	if kv == nil {
		return nil
	}
	dl, err := objects.VerifyDeviceList(raw, now)
	if err != nil {
		return nil
	}
	if n := min(dl.Body.GetLastLane(), identity.MaxLane); n > lastLane(kv) {
		return kv.Put([]byte(lastLaneKey), []byte{byte(n)})
	}
	return nil
}

func signedDeviceList(known *objects.DeviceList, account *identity.Account, device *identity.Device, now time.Time, takeOver bool) ([]byte, error) {
	if known != nil && known.Contains(device.Public()) && !takeOver {
		if time.Unix(int64(known.Env.NotAfter), 0).Sub(now) >= deviceListRenewBefore {
			return known.Env.Raw, nil
		}
		return account.RenewDeviceList(known, now)
	}
	return account.IssueDeviceList(known, device, now, takeOver)
}

// StartupDeviceList is the list a profile hands out at its start (it goes into the card before the runtime exists): the one
// kept in kv, which is the store of PublishNamespace the runtime keeps its own in, read and extended in the same way.
func StartupDeviceList(kv KV, account *identity.Account, device *identity.Device, now time.Time) ([]byte, error) {
	var known *objects.DeviceList
	var kept []byte
	if b, err := kv.Get([]byte(devicesKey)); err == nil {
		kept = b
		if dl, err := objects.VerifyDeviceList(b, now); err == nil && dl.NodeID == [32]byte(account.NodeID()) {
			known = dl
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	m, err := readMembership(kv)
	if err != nil {
		return nil, err
	}
	m.note(known, device.Public())
	raw, err := m.signed(known, kept, linkedCopy(kv), account, device, now, false, lastLane(kv))
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(raw, kept) {
		if err := kv.Put([]byte(devicesKey), raw); err != nil {
			return nil, err
		}
	}
	return raw, nil
}

// AddLinkedDevice puts a device that is being linked (devlink) into the account's device list, as a device that is not the
// primary one, and publishes the list. It returns the list the new device is to hold. Only the device that is the primary one
// does this; the list read–modify–write rule of MULTIDEVICE-1 applies (nothing is dropped, the number rises).
func (r *Runtime) AddLinkedDevice(key []byte) ([]byte, error) {
	if !r.DeviceRole().Primary {
		return nil, ErrNotPrimary
	}
	k, err := keys.Parse(key)
	if err != nil {
		return nil, err
	}
	d := &r.devList
	d.mu.Lock()
	now := r.clock.Now()
	cur, err := r.deviceListLocked(now, false)
	if err != nil {
		d.mu.Unlock()
		return nil, err
	}
	known, err := objects.VerifyDeviceList(cur, now)
	if err != nil {
		d.mu.Unlock()
		return nil, err
	}
	raw, err := r.cfg.Account.IssueDeviceListFor(known, k, now, false)
	var kv KV
	if r.cfg.Store != nil {
		kv = r.cfg.Store.Store(PublishNamespace)
	}
	if err == nil {
		raw, err = r.numberLinked(raw, k, lastLane(kv), now)
	}
	if err == nil {
		err = keepLastLane(kv, raw, now)
	}
	if err == nil && !bytes.Equal(raw, cur) {
		if r.cfg.Store != nil {
			err = r.cfg.Store.Store(PublishNamespace).Put([]byte(devicesKey), raw)
		}
		if err == nil {
			d.raw = raw
			if r.cardBook != nil {
				if dl, verr := objects.VerifyDeviceList(raw, now); verr == nil {
					_ = r.cardBook.AddDeviceList(dl)
				}
			}
		}
	}
	d.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if cl := r.DHT(); cl != nil && r.listed() {
		cl.PublishNow()
	}
	return raw, nil
}

// numberLinked numbers the lanes of the list that adds a linked device with key k; a linking that gets no number is
// refused (identity.ErrLanesExhausted).
func (r *Runtime) numberLinked(raw []byte, k keys.AKey, floor uint32, now time.Time) ([]byte, error) {
	dl, err := objects.VerifyDeviceList(raw, now)
	if err != nil {
		return nil, err
	}
	out, err := r.cfg.Account.NumberDeviceList(dl, r.cfg.Device.Public(), floor, now)
	if err != nil {
		return nil, err
	}
	if dl, err = objects.VerifyDeviceList(out, now); err != nil {
		return nil, err
	}
	if identity.DeviceRole(dl, k).Lane == 0 {
		return nil, identity.ErrLanesExhausted
	}
	return out, nil
}

// ErrNotPrimary refuses to link a device from one that is not the primary device of the account.
var ErrNotPrimary = errors.New("node: only the primary device links another one")

// ErrNotCaughtUp refuses to make this device the primary one before its log has reached the head of the primary device.
var ErrNotCaughtUp = errors.New("node: this device has not caught up with the primary device")

// SetCaughtUpCheck sets the answer to "has this device's log reached the head of the primary device?"; nil removes it.
func (r *Runtime) SetCaughtUpCheck(f func() bool) {
	if f == nil {
		r.caughtUp.Store(nil)
		return
	}
	r.caughtUp.Store(&f)
}

// DeviceInfo is a device of the account as the list names it.
type DeviceInfo struct {
	Key     []byte
	Label   string
	Added   time.Time
	Primary bool
	This    bool
}

// AccountDevices lists the devices of the account by the newest list this node knows, this one first.
func (r *Runtime) AccountDevices() []DeviceInfo {
	now := r.clock.Now()
	raw, err := r.currentDeviceList(now)
	if err != nil {
		return nil
	}
	dl, err := objects.VerifyDeviceList(raw, now)
	if err != nil {
		return nil
	}
	me := r.cfg.Device.Public()
	var out []DeviceInfo
	for _, d := range dl.Devices() {
		k, err := keys.Parse(d.GetKey())
		if err != nil {
			continue
		}
		out = append(out, DeviceInfo{Key: k, Label: d.GetLabel(), Added: time.Unix(int64(d.GetAdded()), 0),
			Primary: d.GetFlags()&objects.DevicePrimary != 0, This: k.Equal(me)})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].This && !out[j].This })
	return out
}
