package app

import "github.com/echofog/echofog-core/internal/v2/identity"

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

// MakeDevicePrimary signs the list in which this device is the first and primary one; the others stay listed but read only.
func (a *App) MakeDevicePrimary() error {
	rt, ok := a.cfg.Runtime.(deviceRuntime)
	if !ok {
		return nil
	}
	return rt.MakeDevicePrimary()
}
