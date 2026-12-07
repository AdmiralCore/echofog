package app

import (
	"context"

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
}

// DeviceState reports the role of this device. A runtime that knows no device list is a lone, writing device.
func (a *App) DeviceState() DeviceState {
	rt, ok := a.cfg.Runtime.(deviceRuntime)
	if !ok {
		return DeviceState{Devices: 1, Primary: true}
	}
	r := rt.DeviceRole()
	st := DeviceState{Devices: r.Devices, Primary: r.Primary, ReadOnly: !r.Writer}
	if st.ReadOnly {
		st.Banner = ReadOnlyDeviceText
	}
	return st
}

// DeviceView is a device of the account for the list of devices in the settings.
type DeviceView struct {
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
		out = append(out, DeviceView{Label: d.Label, Primary: d.Primary, This: d.This, Added: d.Added.Unix()})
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

// DeviceRevoked does what follows the removal of a device of the account, and is to be called by whatever removes one,
// before anything more is written. The spaces have no key of their own and every letter is sealed for one device of the
// signed list, so nothing new is sealed for a removed device. What it keeps is the copy of the account it was linked
// with: the invitations in it are ended. It tells how many.
func (a *App) DeviceRevoked(ctx context.Context) (int, error) {
	return a.RevokeAccountInvites(ctx)
}
