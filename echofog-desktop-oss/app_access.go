package main

import (
	"errors"
	"log/slog"
	"os"

	api "github.com/echofog/echofog-core/pkg/api/node"
)

// GetAccessStatus returns who may reach this node (public or hidden), its invitation link and who
// joined with it.
func (a *App) GetAccessStatus() (api.AccessStatus, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return api.AccessStatus{}, errNodeNotStarted
	}
	return nodeAPI.GetAccessStatus()
}

// SetAccessMode saves "public" or "hidden" for the next start of the node.
func (a *App) SetAccessMode(mode string) error {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return errNodeNotStarted
	}
	return windowAccessError(nodeAPI.SetAccessMode(mode))
}

// windowAccessError is what the window gets of a refused access mode. It receives the text of an
// error alone, so a refusal it words itself goes as its code.
func windowAccessError(err error) error {
	if errors.Is(err, api.ErrAccessNoListen) {
		return errors.New(api.AccessNoListenCode)
	}
	return err
}

// GetDeviceState tells whether this device may write or only reads, because the account is open on another one.
func (a *App) GetDeviceState() (api.DeviceStateDTO, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return api.DeviceStateDTO{}, errNodeNotStarted
	}
	return nodeAPI.GetDeviceState()
}

// GetDevices lists the devices of the account, this one first.
func (a *App) GetDevices() ([]api.DeviceDTO, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return nil, errNodeNotStarted
	}
	return nodeAPI.GetDevices()
}

// LinkDeviceScan takes the text a new device shows in; the digits stay on the screen of the new device.
func (a *App) LinkDeviceScan(text string) (string, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return "", errNodeNotStarted
	}
	return nodeAPI.LinkDeviceScan(text)
}

// LinkDeviceConfirm is the answer of the person: link it (true, with the digits of the new device) or not (false). A yes hands
// over the account, so it takes the app password again, under the same slow-down as the login.
func (a *App) LinkDeviceConfirm(yes bool, code, appPassword string) error {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return errNodeNotStarted
	}
	if yes {
		if err := a.checkPassword(appPassword); err != nil {
			return err
		}
	}
	return nodeAPI.LinkDeviceConfirm(yes, code, appPassword)
}

// TakeOverAccount makes this device the main one when the old one is gone: every other device is removed. It takes the
// app password again, under the same slow-down as the login.
func (a *App) TakeOverAccount(appPassword string) error {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return errNodeNotStarted
	}
	if err := a.checkPassword(appPassword); err != nil {
		return err
	}
	return nodeAPI.TakeOverAccount(appPassword)
}

// MakeDevicePrimary makes this device the main one of the account.
func (a *App) MakeDevicePrimary() error {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return errNodeNotStarted
	}
	return nodeAPI.MakeDevicePrimary()
}

// RotateAccessSecret makes a new invitation link; the old one lets nobody new in.
func (a *App) RotateAccessSecret() (string, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return "", errNodeNotStarted
	}
	return nodeAPI.RotateAccessSecret()
}

// RemoveJoinedPeer takes somebody off the list of those who joined with the link.
func (a *App) RemoveJoinedPeer(peerID string) error {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return errNodeNotStarted
	}
	return nodeAPI.RemoveJoinedPeer(peerID)
}

// ParseInvite reads an invitation link, to show what it is before connecting.
func (a *App) ParseInvite(link string) (api.InviteInfo, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return api.InviteInfo{}, errNodeNotStarted
	}
	return nodeAPI.ParseInvite(link)
}

// RevokeDevice removes a lost device from the account.
func (a *App) RevokeDevice(id string) error {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return errNodeNotStarted
	}
	return nodeAPI.RevokeDevice(id)
}

// WipeRevokedDevice erases the open profile once the core says it is a linked copy that was removed from its account
// (DEVICE-REVOKE-1). It needs no password: the page cannot make the core say so.
func (a *App) WipeRevokedDevice() error {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return errNodeNotStarted
	}
	st, err := nodeAPI.GetDeviceState()
	if err != nil {
		return err
	}
	if !st.Erase {
		return errors.New("this profile was not removed from its account")
	}
	a.mu.Lock()
	svc, name := a.profileService, a.activeProfile
	if a.api != nil {
		a.api.StopNode()
		a.api = nil
	}
	a.activeProfile = ""
	a.mu.Unlock()
	if err := nodeAPI.TriggerPanicButton(); err != nil {
		slog.Warn("The keys of the profile could not be wiped from memory", "error", err)
	}
	if svc == nil {
		return errors.New("profile service unavailable")
	}
	if err := svc.ValidateProfileName(name); err != nil {
		return err
	}
	dir, err := svc.GetProfileDir(name)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}
