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
	mu          sync.Mutex
	raw         []byte // the list of the account this device has accepted; it never runs out here
	provisional []byte // what goes into the card of a device that list does not hold; never published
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
		held, err := r.publishedList()
		if err != nil {
			return err
		}
		if !bytes.Equal(held, raw) {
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

// currentDeviceList is the list this device puts into its cards and letters: the accepted list of the account
// (accountList) while it holds this device, otherwise a list of this device alone that is never published and that
// those who know the account do not take.
func (r *Runtime) currentDeviceList(now time.Time) ([]byte, error) {
	d := &r.devList
	d.mu.Lock()
	defer d.mu.Unlock()
	return r.deviceListLocked(now)
}

// publishedList is the list this device may put into the DHT: the accepted list of the account while it holds this
// device; nil otherwise. A removed or not yet listed device would put its own over the account's.
func (r *Runtime) publishedList() ([]byte, error) {
	dl, err := r.accountList()
	if err != nil || dl == nil || r.Revoked() || !dl.Contains(r.cfg.Device.Public()) {
		return nil, err
	}
	return dl.Env.Raw, nil
}

// accountList is the accepted list of the account; nil: none yet.
func (r *Runtime) accountList() (*objects.DeviceList, error) {
	d := &r.devList
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, err := r.deviceListLocked(r.clock.Now()); err != nil {
		return nil, err
	}
	return keptList(d.raw, [32]byte(r.identity.NodeID)), nil
}

func (r *Runtime) deviceListLocked(now time.Time) ([]byte, error) {
	d := &r.devList
	kv := r.publishKV()
	if d.raw == nil && kv != nil {
		if b, err := kv.Get([]byte(devicesKey)); err == nil {
			d.raw = b
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}
	self := [32]byte(r.identity.NodeID)
	m, err := readMembership(kv)
	if err != nil {
		return nil, err
	}
	have := keptList(d.raw, self)
	changed := m.note(have, r.cfg.Device.Public())
	if r.cardBook != nil {
		changed = m.saw(r.cardBook.SeenSeq(self)) || changed
		if bl := r.cardBook.DeviceList(self); bl != nil && (have == nil || bl.Newer(have) || have.By() == nil && bl.By() != nil) {
			if err := bl.Follows(have, m.gone()); err != nil {
				r.log.Debug("node: device list of the account", "err", err)
			} else {
				have = bl
				changed = m.note(have, r.cfg.Device.Public()) || changed
			}
		}
	}
	have, err = m.maintain(have, kv, r.cfg.Account, r.cfg.Device, now)
	if err != nil {
		return nil, err
	}
	changed = m.note(have, r.cfg.Device.Public()) || changed
	if have != nil && !bytes.Equal(have.Env.Raw, d.raw) {
		if err := r.keepDeviceList(have.Env.Raw); err != nil {
			return nil, err
		}
	}
	if changed {
		if err := writeMembership(kv, m); err != nil {
			return nil, err
		}
	}
	if m.holds(have, r.cfg.Device.Public()) {
		return have.Env.Raw, nil
	}
	if p, err := objects.VerifyDeviceList(d.provisional, now); err == nil {
		return p.Env.Raw, nil
	}
	if d.provisional, err = aloneList(r.cfg.Account, r.cfg.Device, now); err != nil {
		return nil, err
	}
	return d.provisional, nil
}

// keepDeviceList writes raw down as the accepted list and hands it to the card book. r.devList.mu is held.
func (r *Runtime) keepDeviceList(raw []byte) error {
	if kv := r.publishKV(); kv != nil {
		if err := kv.Put([]byte(devicesKey), raw); err != nil {
			return err
		}
	}
	r.devList.raw = raw
	// the card of a session is the first thing a peer gets: it carries the accepted list, not the one of the start
	if r.cfg.Cards != nil {
		if err := r.cfg.Cards.SetDevices(raw); err != nil {
			r.log.Debug("node: the device list of the card", "err", err) // a list that does not hold this device
		}
	}
	if r.cardBook != nil {
		if dl, err := objects.VerifyKeptDeviceList(raw); err == nil {
			if err := r.cardBook.AddDeviceList(dl); err != nil {
				r.log.Debug("node: own device list in the card book", "err", err)
			}
		}
	}
	return nil
}

// DeviceRole is what this device may do with the account (identity.Role): the primary device writes to the logs, another
// one only reads until the primary one hands the role over. Without an accepted list that holds it, it may nothing.
func (r *Runtime) DeviceRole() identity.Role {
	dl, err := r.accountList()
	if err != nil || dl == nil {
		return identity.Role{Devices: 1}
	}
	role := identity.DeviceRole(dl, r.cfg.Device.Public())
	if m, err := readMembership(r.publishKV()); err != nil || m.Gone {
		role.Listed, role.Primary, role.Writer = false, false, false
	}
	return role
}

// MakeDevicePrimary has nothing to do on the primary device; another one cannot take the role: the primary device hands
// it over (HandOverPrimary), and a lost one is replaced by taking the account over (ResetDevices).
func (r *Runtime) MakeDevicePrimary() error {
	if r.Revoked() {
		return ErrRevoked
	}
	if !r.DeviceRole().Primary {
		return ErrNotCaughtUp
	}
	return nil
}

// HandOverPrimary makes the listed device with the key the primary one. Only the primary device does it.
func (r *Runtime) HandOverPrimary(key []byte) error {
	k, err := keys.Parse(key)
	if err != nil {
		return err
	}
	err = r.changeList(func(have *objects.DeviceList, _ *membership, now time.Time) ([]byte, error) {
		if !have.Contains(k) {
			return nil, ErrNoSuchDevice
		}
		return r.cfg.Account.IssueDeviceListFor(have, k, now, true)
	})
	if err != nil {
		return err
	}
	r.publishList()
	r.tellDeviceList()
	return nil
}

// changeList signs the list make drafts from the accepted one, as the primary device.
func (r *Runtime) changeList(make func(have *objects.DeviceList, m *membership, now time.Time) ([]byte, error)) error {
	d := &r.devList
	d.mu.Lock()
	defer d.mu.Unlock()
	now := r.clock.Now()
	if _, err := r.deviceListLocked(now); err != nil {
		return err
	}
	kv := r.publishKV()
	m, err := readMembership(kv)
	if err != nil {
		return err
	}
	have := keptList(d.raw, [32]byte(r.identity.NodeID))
	if m.Gone {
		return ErrRevoked
	}
	if have == nil || !bytes.Equal(have.Primary(), r.cfg.Device.Public()) {
		return ErrNotPrimary
	}
	draft, err := make(above(have, m.Seen), &m, now)
	if err != nil || bytes.Equal(draft, have.Env.Raw) {
		return err
	}
	raw, err := r.cfg.Account.SignDeviceList(draft, have, r.cfg.Device)
	if err != nil {
		return err
	}
	if err := keepLastLane(kv, raw, now); err != nil {
		return err
	}
	if err := writeMembership(kv, m); err != nil {
		return err
	}
	return r.keepDeviceList(raw)
}

func (r *Runtime) publishList() {
	if cl := r.DHT(); cl != nil && r.listed() {
		cl.PublishNow()
	}
}

// sawList remembers the number of a list of the account, taken or not: what is signed here goes above it.
func (r *Runtime) sawList(seq uint64) {
	d := &r.devList
	d.mu.Lock()
	defer d.mu.Unlock()
	kv := r.publishKV()
	if m, err := readMembership(kv); err == nil && m.saw(seq) {
		_ = writeMembership(kv, m)
	}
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
	r.sawList(dl.Env.Seq)
	d := &r.devList
	d.mu.Lock()
	before := d.raw
	err = r.cardBook.AddDeviceList(dl)
	_, ierr := r.deviceListLocked(now)
	raw := d.raw
	d.mu.Unlock()
	if err != nil && !errors.Is(err, objects.ErrEquivocation) && !errors.Is(err, objects.ErrListRefused) {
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

// StartupDeviceList is the list a profile hands out at its start (it goes into the card before the runtime exists), read
// from kv, which is the store of PublishNamespace the runtime keeps its own in.
func StartupDeviceList(kv KV, account *identity.Account, device *identity.Device, now time.Time) ([]byte, error) {
	var kept []byte
	if b, err := kv.Get([]byte(devicesKey)); err == nil {
		kept = b
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	m, err := readMembership(kv)
	if err != nil {
		return nil, err
	}
	have := keptList(kept, [32]byte(account.NodeID()))
	m.note(have, device.Public())
	if have, err = m.maintain(have, kv, account, device, now); err != nil {
		return nil, err
	}
	m.note(have, device.Public())
	if have != nil && !bytes.Equal(have.Env.Raw, kept) {
		if err := kv.Put([]byte(devicesKey), have.Env.Raw); err != nil {
			return nil, err
		}
	}
	if err := writeMembership(kv, m); err != nil {
		return nil, err
	}
	if m.holds(have, device.Public()) {
		return have.Env.Raw, nil
	}
	return aloneList(account, device, now)
}

// AddLinkedDevice puts a device that is being linked (devlink) into the account's device list, as a device that is not the
// primary one, and publishes the list. It returns the list the new device is to hold. Only the primary device does this.
func (r *Runtime) AddLinkedDevice(key []byte) ([]byte, error) {
	k, err := keys.Parse(key)
	if err != nil {
		return nil, err
	}
	err = r.changeList(func(have *objects.DeviceList, m *membership, now time.Time) ([]byte, error) {
		if m.revoked(k) {
			return nil, identity.ErrDeviceRemoved
		}
		if have.Contains(k) {
			return have.Env.Raw, nil
		}
		raw, err := r.cfg.Account.IssueDeviceListFor(have, k, now, false)
		if err != nil {
			return nil, err
		}
		return r.numberLinked(raw, k, lastLane(r.publishKV()), now)
	})
	if err != nil {
		return nil, err
	}
	r.publishList()
	r.tellDeviceList() // the devices linked before learn of the new one
	return r.currentDeviceList(r.clock.Now())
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

// ErrNotCaughtUp refuses to make this device the primary one: only the primary device hands the role over.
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

// PrimaryDeviceList is the accepted list of the account, on its primary device only: what the records of the groups
// are written from; nil on any other device.
func (r *Runtime) PrimaryDeviceList() []byte {
	if !r.DeviceRole().Primary {
		return nil
	}
	dl, err := r.accountList()
	if err != nil || dl == nil {
		return nil
	}
	return dl.Env.Raw
}

// AccountDevices lists the devices of the account by the newest list this node knows, this one first.
func (r *Runtime) AccountDevices() []DeviceInfo {
	dl, err := r.accountList()
	if err != nil || dl == nil {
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
