package node

// Removing a device from the account (DEVICE-REVOKE-1, 1047b). A device is removed only when a signed list says so:
// its key is among the removed ones, or a reset came after it and left it out (objects.md §6). A list that merely lacks
// a device is old, or of a signer that does not know it: the device waits and erases nothing. What was removed is kept
// beside the list and carried into every list signed later, so that a signer that had not heard cannot take it back.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
)

var (
	// ErrRevoked refuses what a device that was removed from the account may not do any more.
	ErrRevoked = errors.New("node: this device was removed from the account")
	// ErrRevokeSelf refuses to remove the device the request comes from.
	ErrRevokeSelf = errors.New("node: a device does not remove itself")
	// ErrNoSuchDevice refuses to remove a device the list does not hold.
	ErrNoSuchDevice = errors.New("node: no such device in the list")
	// ErrTooManyRemoved refuses a removal the list has no room for: none is forgotten to make some.
	ErrTooManyRemoved = errors.New("node: the list of removed devices is full")
	// ErrLinkedCopy refuses a copy made by a device link to take the account over.
	ErrLinkedCopy = errors.New("node: a linked copy does not take the account over")
)

// LinkedKey marks, in the store of PublishNamespace, a profile that is a copy made by a device link.
const LinkedKey = "linked"

// RestoredKey marks a profile restored from the phrase: it signs no list until the account's list reaches it or it takes
// the account over (the hosts set it together with the button that takes over).
const RestoredKey = "restored"

const (
	membershipKey = "membership"
	maxRevoked    = 64 // objects.md §6
)

// membership is what this device remembers beside the device list, one record of PublishNamespace.
type membership struct {
	First   uint64   `json:"first,omitempty"`   // added_seq of this device in the last list that held it
	Gone    bool     `json:"gone,omitempty"`    // this device was removed
	Revoked [][]byte `json:"revoked,omitempty"` // every removed key of every accepted list
	Seen    uint64   `json:"seen,omitempty"`    // the highest number of a list of the account, taken or not
}

func readMembership(kv KV) (m membership, err error) {
	if kv == nil {
		return m, nil
	}
	raw, err := kv.Get([]byte(membershipKey))
	if errors.Is(err, store.ErrNotFound) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(raw, &m)
}

func writeMembership(kv KV, m membership) error {
	if kv == nil {
		return nil
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return kv.Put([]byte(membershipKey), raw)
}

func (m *membership) revoked(key []byte) bool {
	return slices.ContainsFunc(m.Revoked, func(k []byte) bool { return bytes.Equal(k, key) })
}

func (m *membership) gone() map[string]bool {
	out := map[string]bool{}
	for _, k := range m.Revoked {
		out[string(k)] = true
	}
	return out
}

func (m *membership) saw(seq uint64) bool {
	if seq <= m.Seen {
		return false
	}
	m.Seen = seq
	return true
}

// holds reports that have is a list this device is a device of.
func (m *membership) holds(have *objects.DeviceList, self keys.AKey) bool {
	return !m.Gone && have != nil && have.Contains(self)
}

// note takes what an accepted list says: its removals, and whether it removes self (objects.md §6): by name, or by a
// takeover that came after self was added and left it out. It reports whether m changed.
func (m *membership) note(have *objects.DeviceList, self keys.AKey) (changed bool) {
	if have == nil {
		return false
	}
	for _, k := range have.Revoked() {
		if !m.revoked(k) {
			m.Revoked, changed = append(m.Revoked, bytes.Clone(k)), true
		}
	}
	changed = m.saw(have.Env.Seq) || changed
	if m.Gone {
		return changed
	}
	if m.revoked(self) {
		m.Gone = true
		return true
	}
	for _, d := range have.Devices() {
		if bytes.Equal(d.GetKey(), self) {
			if first := d.GetAddedSeq(); first != 0 && first != m.First {
				m.First, changed = first, true
			} else if m.First == 0 {
				m.First, changed = have.Env.Seq, true
			}
			return changed
		}
	}
	if m.First != 0 && have.ResetSeq() > m.First {
		m.Gone, changed = true, true
	}
	return changed
}

// above is have as if numbered at least seen: what is drafted from it goes above that.
func above(have *objects.DeviceList, seen uint64) *objects.DeviceList {
	env := *have.Env
	env.Seq = max(env.Seq, seen)
	out := *have
	out.Env = &env
	return &out
}

// maintain is the accepted list after what this device owes it. Only the primary device signs: again when the term ends,
// when a list that was not taken holds a higher number, when a lane or a removal is missing. A profile with no list makes
// the first one of a new account; one made by a link or restored from the phrase makes none.
func (m *membership) maintain(have *objects.DeviceList, kv KV, account *identity.Account, device *identity.Device, now time.Time) (*objects.DeviceList, error) {
	me := device.Public()
	var draft []byte
	var err error
	switch {
	case m.Gone:
		return have, nil
	case have == nil:
		if marked(kv, LinkedKey) || marked(kv, RestoredKey) {
			return nil, nil
		}
		if draft, err = account.IssueDeviceList(nil, device, now, false); err != nil {
			return nil, err
		}
	case !bytes.Equal(have.Primary(), me):
		return have, nil
	default:
		draft = have.Env.Raw
		base := above(have, m.Seen)
		lacks := slices.ContainsFunc(m.Revoked, func(k []byte) bool { return !have.IsRevoked(k) })
		switch {
		case lacks:
			draft, err = account.IssueDeviceListWithout(base, m.Revoked, have.ResetSeq(), me, now)
		case !bytes.Equal(have.By(), me) || m.Seen > have.Env.Seq || time.Unix(int64(have.Env.NotAfter), 0).Sub(now) < deviceListRenewBefore:
			draft, err = account.RenewDeviceList(base, now)
		}
		if err != nil {
			return nil, err
		}
		d, err := objects.VerifyKeptDeviceList(draft)
		if err != nil {
			return nil, err
		}
		if draft, err = account.NumberDeviceList(d, me, lastLane(kv), now); err != nil {
			return nil, err
		}
		if bytes.Equal(draft, have.Env.Raw) {
			return have, nil
		}
	}
	raw, err := account.SignDeviceList(draft, have, device)
	if err != nil {
		return nil, err
	}
	if err := keepLastLane(kv, raw, now); err != nil {
		return nil, err
	}
	return objects.VerifyKeptDeviceList(raw)
}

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

// aloneList holds this device and nothing else, for the card of a device the account's list does not hold. No device
// signs it, so it settles nothing: any signed list of the account replaces it.
func aloneList(account *identity.Account, device *identity.Device, now time.Time) ([]byte, error) {
	return account.IssueDeviceList(nil, device, now, false)
}

func marked(kv KV, key string) bool {
	if kv == nil {
		return false
	}
	_, err := kv.Get([]byte(key))
	return err == nil
}

// RevokeDevice removes a device from the account's list (the lost phone) and publishes the list. Only the primary device
// does it, never to itself. The newest list is read first (from the DHT too, if it answers soon).
func (r *Runtime) RevokeDevice(key []byte) error {
	if r.Revoked() {
		return ErrRevoked
	}
	k, err := keys.Parse(key)
	if err != nil {
		return err
	}
	if k.Equal(r.cfg.Device.Public()) {
		return ErrRevokeSelf
	}
	if r.DHT() != nil {
		ctx, cancel := context.WithTimeout(r.ctx, 5*time.Second)
		_, _ = r.AdoptOwnDeviceList(ctx) // best effort: another device may have added one
		cancel()
	}
	err = r.changeList(func(have *objects.DeviceList, m *membership, now time.Time) ([]byte, error) {
		if !have.Contains(k) {
			if m.revoked(k) {
				return have.Env.Raw, nil
			}
			return nil, ErrNoSuchDevice
		}
		if len(m.Revoked) >= maxRevoked {
			return nil, ErrTooManyRemoved
		}
		m.Revoked = append(m.Revoked, bytes.Clone(k))
		return r.cfg.Account.IssueDeviceListWithout(have, m.Revoked, have.ResetSeq(), r.cfg.Device.Public(), now)
	})
	if err != nil {
		return err
	}
	r.publishList()
	r.tellDeviceList(k) // into its queue: it need not be found anywhere
	return nil
}

func (r *Runtime) publishKV() KV {
	if r.cfg.Store == nil {
		return nil
	}
	return r.cfg.Store.Store(PublishNamespace)
}

// CanTakeOver reports that taking the account over is offered here: this device is neither the primary one, nor removed,
// nor a copy made by a link.
func (r *Runtime) CanTakeOver() bool {
	return !r.Revoked() && !marked(r.publishKV(), LinkedKey) && !r.DeviceRole().Primary
}

// ResetDevices is ResetDevicesAbove for a caller that has no conversation logs to look into.
func (r *Runtime) ResetDevices() error { return r.ResetDevicesAbove(0) }

// ResetDevicesAbove takes the account over: the list holds this device alone, as the primary one and in a new lane, and every
// device that was there before is removed, known or not. It is for the owner of the phrase who lost the primary device;
// a copy made by a link may not. written is the highest lane the conversation logs of this device hold: the new lane is
// above it too. The devices that were removed are told in their own queues, where one is known.
func (r *Runtime) ResetDevicesAbove(written uint32) error {
	if r.Revoked() {
		return ErrRevoked
	}
	if marked(r.publishKV(), LinkedKey) {
		return ErrLinkedCopy
	}
	if r.DHT() != nil {
		ctx, cancel := context.WithTimeout(r.ctx, 5*time.Second)
		_, _ = r.AdoptOwnDeviceList(ctx) // best effort: the newest list names every device to remove
		cancel()
	}
	var before []keys.AKey
	for _, d := range r.AccountDevices() {
		if !d.This {
			before = append(before, d.Key)
		}
	}
	if err := r.takeOver(written); err != nil {
		return err
	}
	r.publishList()
	r.tellDeviceList(before...)
	return nil
}

func (r *Runtime) takeOver(written uint32) error {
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
	base := have
	if base != nil {
		base = above(base, m.Seen)
	}
	draft, err := r.cfg.Account.ResetDeviceList(base, r.cfg.Device.Public(), max(lastLane(kv), written, 1), now)
	if err != nil {
		return err
	}
	raw, err := r.cfg.Account.SignDeviceList(draft, have, r.cfg.Device)
	if err != nil {
		return err
	}
	if err := keepLastLane(kv, raw, now); err != nil {
		return err
	}
	return r.keepDeviceList(raw)
}

// Revoked reports that this device was removed from the account.
func (r *Runtime) Revoked() bool {
	d := &r.devList
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, err := r.deviceListLocked(r.clock.Now()); err != nil {
		return false
	}
	m, err := readMembership(r.publishKV())
	return err == nil && m.Gone
}

// RevokedCopy reports a removed device whose profile is a copy made by a link: it is to be erased. A profile made from the
// phrase is kept: the person deletes it by hand.
func (r *Runtime) RevokedCopy() bool {
	if !r.Revoked() {
		return false
	}
	_, err := r.publishKV().Get([]byte(LinkedKey))
	return err == nil
}
