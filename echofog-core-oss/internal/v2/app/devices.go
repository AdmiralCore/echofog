package app

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// deviceRuntime is the part of *node.Runtime that knows the role of this device in the account's device list.
type deviceRuntime interface {
	DeviceRole() identity.Role
	MakeDevicePrimary() error
}

// DeviceState is what the UI shows about this device when the account is open on more than one (MULTIDEVICE-1).
type DeviceState struct {
	Devices  int    // devices in the account's list
	Primary  bool   // this device is the primary one
	ReadOnly bool   // this device may not write to chats yet: show Banner and the button
	Banner   string // the text of the banner; empty when ReadOnly is false
	Revoked  bool   // this device was removed from the account (DEVICE-REVOKE-1)
	Erase    bool   // and its profile is a copy made by a link: it is to be erased
	// CanTakeOver: the person who lost the primary device may make this one it (1052)
	CanTakeOver bool
}

// RevokedDeviceText is what a removed device shows.
const RevokedDeviceText = "Это устройство отключено от аккаунта"

// deviceRevoker is the part of the runtime that removes a lost device (DEVICE-REVOKE-1).
type deviceRevoker interface {
	RevokeDevice(key []byte) error
	Revoked() bool
	RevokedCopy() bool
}

// DeviceState reports the role of this device. A runtime that knows no device list is a lone, writing device.
func (a *App) DeviceState() DeviceState { return deviceStateOf(a.cfg.Runtime) }

func deviceStateOf(runtime any) DeviceState {
	rt, ok := runtime.(deviceRuntime)
	if !ok {
		return DeviceState{Devices: 1, Primary: true}
	}
	r := rt.DeviceRole()
	st := DeviceState{Devices: r.Devices, Primary: r.Primary, ReadOnly: !r.Writer && !r.Listed}
	// a listed device writes in its own lane, once it has one
	st.ReadOnly = st.ReadOnly || r.Devices > 1 && r.Lane == 0
	if st.ReadOnly {
		st.Banner = ReadOnlyDeviceText
	}
	if rv, ok := runtime.(deviceRevoker); ok && rv.Revoked() {
		st.Revoked, st.Erase, st.ReadOnly, st.Banner = true, rv.RevokedCopy(), true, RevokedDeviceText
	}
	if t, ok := runtime.(takeoverRuntime); ok {
		st.CanTakeOver = t.CanTakeOver()
	}
	return st
}

// takeoverRuntime is the part of the runtime that takes the account over (1052).
type takeoverRuntime interface {
	CanTakeOver() bool
	ResetDevicesAbove(written uint32) error
}

// takeOverAccount asks for the proof of who holds the device and takes the account over. A host that has no way to ask
// does not do it.
func takeOverAccount(rt takeoverRuntime, auth func(string) error, password string, written uint32) error {
	if auth == nil {
		return ErrLinkOwner
	}
	if err := auth(password); err != nil {
		return err
	}
	return rt.ResetDevicesAbove(written)
}

// TakeOverAccount makes this device the primary one when the old one is gone: every other device of the account is
// removed, and what the removed copies keep is ended. password is the app password (a phone has none: its host has
// asked the system who holds it).
func (a *App) TakeOverAccount(password string) error {
	rt, ok := a.cfg.Runtime.(takeoverRuntime)
	if !ok {
		return ErrLinkOff
	}
	var written uint32
	if a.cfg.Convs != nil {
		var err error
		if written, err = a.cfg.Convs.Log().HighestOwnLane(); err != nil {
			return err
		}
	}
	if err := takeOverAccount(rt, a.cfg.TakeOverAuth, password, written); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), afterRevoke)
	defer cancel()
	if _, err := a.DeviceRevoked(ctx); err != nil {
		return fmt.Errorf("app: the account is taken over, the old invitations are not ended yet: %w", err)
	}
	return nil
}

// DeviceView is a device of the account for the list of devices in the settings.
type DeviceView struct {
	ID      string // the hex of the device key, what RevokeDevice takes
	Label   string
	Primary bool
	This    bool
	Added   int64
}

// deviceLister is the part of the runtime that names the devices of the account.
type deviceLister interface {
	AccountDevices() []node.DeviceInfo
}

// Devices lists the devices of the account, this one first; a runtime that knows no list gives this device alone.
func (a *App) Devices() []DeviceView {
	rt, ok := a.cfg.Runtime.(deviceLister)
	if !ok {
		return []DeviceView{{This: true, Primary: true}}
	}
	var out []DeviceView
	for _, d := range rt.AccountDevices() {
		out = append(out, DeviceView{ID: hex.EncodeToString(d.Key), Label: d.Label, Primary: d.Primary, This: d.This, Added: d.Added.Unix()})
	}
	return out
}

// MakeDevicePrimary signs the list in which this device is the first and primary one; the others stay listed but read only.
func (a *App) MakeDevicePrimary() error {
	rt, ok := a.cfg.Runtime.(deviceRuntime)
	if !ok {
		return nil
	}
	return rt.MakeDevicePrimary()
}

// afterRevoke bounds what follows a removal.
const afterRevoke = 30 * time.Second

// RevokeDevice removes the device named by id (DeviceView.ID) from the account: the lost one.
func (a *App) RevokeDevice(id string) error {
	rv, _ := a.cfg.Runtime.(deviceRevoker)
	if err := revokeByID(rv, id); err != nil {
		return err
	}
	// the removal holds; what the removed copy keeps is ended after it
	ctx, cancel := context.WithTimeout(context.Background(), afterRevoke)
	defer cancel()
	if _, err := a.DeviceRevoked(ctx); err != nil {
		return fmt.Errorf("app: the device is removed, its invitations are not ended yet: %w", err)
	}
	return nil
}

func revokeByID(rv deviceRevoker, id string) error {
	key, err := hex.DecodeString(id)
	if rv == nil || err != nil || len(key) == 0 {
		return errors.New("app: no such device")
	}
	return rv.RevokeDevice(key)
}

// DeviceRevoked does what follows the removal of a device of the account, and is to be called by whatever removes one,
// before anything more is written. The spaces have no key of their own and every letter is sealed for one device of the
// signed list, so nothing new is sealed for a removed device. What it keeps is the copy of the account it was linked
// with: the invitations in it are ended. It tells how many.
func (a *App) DeviceRevoked(ctx context.Context) (int, error) {
	a.recordDevicesEverywhere(ctx) // first: from there on what the removed copy signs does not count in the groups
	return a.RevokeAccountInvites(ctx)
}

// deviceRecorder is the part of the runtime that gives the list the groups are told of (1124).
type deviceRecorder interface{ PrimaryDeviceList() []byte }

// recordDevices writes the account's devices into the log of a group, when the log has to be told. a.spc.pub is held.
func (a *App) recordDevices(ctx context.Context, c convlog.Conv) {
	rt, ok := a.cfg.Runtime.(deviceRecorder)
	if !ok || a.cfg.Convs == nil {
		return
	}
	list := rt.PrimaryDeviceList()
	if list == nil {
		return
	}
	if raw, _, err := a.cfg.Convs.Log().NoteDevices(c, list); err == nil && raw != nil {
		_ = a.cfg.Convs.Publish(ctx, c, raw)
	}
}

func (a *App) recordDevicesEverywhere(ctx context.Context) {
	if a.cfg.Convs == nil {
		return
	}
	l := a.cfg.Convs.Log()
	metas, err := l.Conversations()
	if err != nil {
		return // the next publication of a space record tries again
	}
	a.spc.pub.Lock()
	defer a.spc.pub.Unlock()
	for _, m := range metas {
		if c := convlog.Group(m.Group); m.Kind == convlog.KindGroup && l.Participant(c, l.Self()) {
			a.recordDevices(ctx, c)
		}
	}
}
