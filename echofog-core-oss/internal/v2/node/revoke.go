package node

// Removing a lost device from the account (DEVICE-REVOKE-1). No wire object says "revoked": the main device signs the
// list without the lost one. Two sides remember what the list alone does not tell:
//   - the device that removed another keeps the removed keys, and signs over any later list that brings one back (a device
//     that had not heard renews its older list with a higher number);
//   - every device keeps the keys of the last list that held it: a newer list without it that still names one of those
//     devices removed it. A list that shares none is a profile restored on an empty directory, and revokes nothing.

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
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/store"
)

var (
	// ErrRevoked refuses what a device that was removed from the account may not do any more.
	ErrRevoked = errors.New("node: this device was removed from the account")
	// ErrRevokeSelf refuses to remove the device the request comes from.
	ErrRevokeSelf = errors.New("node: a device does not remove itself")
	// ErrNoSuchDevice refuses to remove a device the list does not hold.
	ErrNoSuchDevice = errors.New("node: no such device in the list")
)

// LinkedKey marks, in the store of PublishNamespace, a profile that is a copy made by a device link.
const LinkedKey = "linked"

const (
	membershipKey = "membership"
	// maxRemoved bounds the removed keys that are remembered; the oldest go first.
	maxRemoved = 64
)

// membership is what this device remembers beside the device list, one record of PublishNamespace.
type membership struct {
	Seq     uint64   `json:"seq,omitempty"`     // the number of the last list that held this device
	Listed  [][]byte `json:"listed,omitempty"`  // the keys of that list
	Gone    bool     `json:"gone,omitempty"`    // this device was removed
	Removed [][]byte `json:"removed,omitempty"` // the keys this device removed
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

func holds(list [][]byte, key []byte) bool {
	return slices.ContainsFunc(list, func(k []byte) bool { return bytes.Equal(k, key) })
}

// note keeps m in step with known, the newest list: while it holds self, its keys are what self was listed with; once a
// newer one removed self, m.Gone is set. It reports whether m changed.
func (m *membership) note(known *objects.DeviceList, self keys.AKey) bool {
	if known == nil {
		return false
	}
	if known.Contains(self) {
		if !m.Gone && m.Seq == known.Env.Seq {
			return false
		}
		m.Seq, m.Gone, m.Listed = known.Env.Seq, false, nil
		for _, d := range known.Devices() {
			m.Listed = append(m.Listed, bytes.Clone(d.GetKey()))
		}
		return true
	}
	// a full list drops its oldest entry for room, which removes nobody on purpose
	if m.Gone || !holds(m.Listed, self) || known.Env.Seq <= m.Seq || len(known.Devices()) >= identity.MaxDevices {
		return false
	}
	for _, d := range known.Devices() {
		if holds(m.Listed, d.GetKey()) {
			m.Gone = true
			return true
		}
	}
	return false
}

// brings reports whether known names a device this one removed.
func (m *membership) brings(known *objects.DeviceList) bool {
	return known != nil && slices.ContainsFunc(known.Devices(), func(d *pb.Device) bool { return holds(m.Removed, d.GetKey()) })
}

// RevokeDevice removes a device from the account's list (the lost phone) and publishes the list. Only the main device does
// it, never to itself. The newest list is read first (from the DHT too, if it answers soon).
func (r *Runtime) RevokeDevice(key []byte) error {
	if r.Revoked() {
		return ErrRevoked
	}
	if !r.DeviceRole().Primary {
		return ErrNotPrimary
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
	if err := r.removeDevice(k); err != nil {
		return err
	}
	r.tellDeviceList(k) // into its queue: it need not be found anywhere
	if cl := r.DHT(); cl != nil && r.listed() {
		cl.PublishNow()
	}
	return nil
}

func (r *Runtime) removeDevice(k keys.AKey) error {
	d := &r.devList
	d.mu.Lock()
	defer d.mu.Unlock()
	now := r.clock.Now()
	cur, err := r.deviceListLocked(now, false)
	if err != nil {
		return err
	}
	known, err := objects.VerifyDeviceList(cur, now)
	if err != nil {
		return err
	}
	kv := r.publishKV()
	m, err := readMembership(kv)
	if err != nil {
		return err
	}
	if !known.Contains(k) {
		if holds(m.Removed, k) {
			return nil
		}
		return ErrNoSuchDevice
	}
	if !holds(m.Removed, k) {
		m.Removed = append(m.Removed, bytes.Clone(k))
		if n := len(m.Removed) - maxRemoved; n > 0 {
			m.Removed = m.Removed[n:]
		}
	}
	if err := writeMembership(kv, m); err != nil {
		return err
	}
	_, err = r.deviceListLocked(now, false) // signs the list without it
	return err
}

func (r *Runtime) publishKV() KV {
	if r.cfg.Store == nil {
		return nil
	}
	return r.cfg.Store.Store(PublishNamespace)
}

// Revoked reports that this device was removed from the account.
func (r *Runtime) Revoked() bool {
	d := &r.devList
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, err := r.deviceListLocked(r.clock.Now(), false); err != nil && !errors.Is(err, ErrRevoked) {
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
