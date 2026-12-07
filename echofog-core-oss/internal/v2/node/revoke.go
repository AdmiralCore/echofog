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
)

// LinkedKey marks, in the store of PublishNamespace, a profile that is a copy made by a device link.
const LinkedKey = "linked"

const (
	membershipKey = "membership"
	maxRevoked    = 64 // objects.md §6
)

// membership is what this device remembers beside the device list, one record of PublishNamespace.
type membership struct {
	First    uint64   `json:"first,omitempty"`    // the number of the first list this device was in
	Survived uint64   `json:"survived,omitempty"` // the last reset a list that held this device carried
	Gone     bool     `json:"gone,omitempty"`     // this device was removed
	Revoked  [][]byte `json:"revoked,omitempty"`  // every removed key heard of
	Reset    uint64   `json:"reset,omitempty"`    // the last reset heard of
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

// note takes what known, a list of the account, says: the removals it brings, and whether it removes self. It reports
// whether m changed.
func (m *membership) note(known *objects.DeviceList, self keys.AKey) (changed bool) {
	if known == nil {
		return false
	}
	for _, k := range known.Revoked() {
		if !holds(m.Revoked, k) {
			m.Revoked, changed = append(m.Revoked, bytes.Clone(k)), true
		}
	}
	reset := known.ResetSeq()
	if reset > m.Reset {
		m.Reset, changed = reset, true
	}
	switch {
	case m.Gone:
	case holds(m.Revoked, self):
		m.Gone, changed = true, true
	case known.Contains(self):
		if m.First == 0 {
			m.First, changed = known.Env.Seq, true
		}
		if reset > m.Survived {
			m.Survived, changed = reset, true
		}
	case m.First != 0 && reset > m.Survived && m.First < reset:
		m.Gone, changed = true, true
	}
	return changed
}

// missing reports whether dl does not carry all the removals m knows of.
func (m *membership) missing(dl *objects.DeviceList) bool {
	return dl.ResetSeq() < m.Reset || slices.ContainsFunc(m.Revoked, func(k []byte) bool { return !dl.IsRevoked(k) })
}

// signed is the list this device goes on with, from known (nil: none). A removed device signs nothing. A copy made by a
// link that is not in the list waits for one that holds it. Any other signs as chooseDeviceList says, and over again if
// the result lacks a removal.
func (m *membership) signed(known *objects.DeviceList, kept []byte, linked bool, account *identity.Account, device *identity.Device, now time.Time, takeOver bool) ([]byte, error) {
	me := device.Public()
	switch {
	case m.Gone && takeOver:
		return nil, ErrRevoked
	case m.Gone && known != nil:
		return known.Env.Raw, nil
	case m.Gone && kept != nil:
		return kept, nil
	case linked && !takeOver && known != nil && m.First != 0 && !known.Contains(me):
		return known.Env.Raw, nil
	}
	raw, err := chooseDeviceList(known, account, device, now, takeOver)
	if err != nil {
		return nil, err
	}
	fresh := known == nil || !bytes.Equal(raw, known.Env.Raw)
	dl, err := objects.VerifyDeviceList(raw, now)
	if err != nil {
		return nil, err
	}
	if m.missing(dl) {
		if raw, err = account.IssueDeviceListWithout(dl, m.Revoked, m.Reset, me, now); err != nil {
			return nil, err
		}
		fresh = true
	}
	if !fresh {
		return raw, nil
	}
	return account.CountersignDeviceList(raw, device)
}

func linkedCopy(kv KV) bool {
	if kv == nil {
		return false
	}
	_, err := kv.Get([]byte(LinkedKey))
	return err == nil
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
		if holds(m.Revoked, k) {
			return nil
		}
		return ErrNoSuchDevice
	}
	if len(m.Revoked) >= maxRevoked {
		return ErrTooManyRemoved
	}
	m.Revoked = append(m.Revoked, bytes.Clone(k))
	if err := writeMembership(kv, m); err != nil {
		return err
	}
	_, err = r.deviceListLocked(now, false) // signs the list that removes it
	return err
}

func (r *Runtime) publishKV() KV {
	if r.cfg.Store == nil {
		return nil
	}
	return r.cfg.Store.Store(PublishNamespace)
}

// ResetDevices signs the list that holds this device alone and removes every other one, known or not: for the person
// who restored the account and does not trust what was linked before. Only the main device.
func (r *Runtime) ResetDevices() error {
	if r.Revoked() {
		return ErrRevoked
	}
	if !r.DeviceRole().Primary {
		return ErrNotPrimary
	}
	var others []keys.AKey
	for _, d := range r.AccountDevices() {
		if !d.This {
			others = append(others, d.Key)
		}
	}
	if err := r.resetDevices(); err != nil {
		return err
	}
	r.tellDeviceList(others...)
	if cl := r.DHT(); cl != nil && r.listed() {
		cl.PublishNow()
	}
	return nil
}

func (r *Runtime) resetDevices() error {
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
	raw, err := r.cfg.Account.ResetDeviceList(known, r.cfg.Device.Public(), now)
	if err != nil {
		return err
	}
	if raw, err = r.cfg.Account.CountersignDeviceList(raw, r.cfg.Device); err != nil {
		return err
	}
	return r.keepDeviceList(raw, now)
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
