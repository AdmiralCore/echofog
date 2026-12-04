package main

import "errors"

// GetReadReceipts reports whether read receipts are sent and shown in direct chats.
func (a *App) GetReadReceipts() (bool, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return false, errors.New("node not started")
	}
	return nodeAPI.ReadReceipts()
}

// SetReadReceipts turns sending and showing of read receipts on or off.
func (a *App) SetReadReceipts(on bool) error {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return errors.New("node not started")
	}
	return nodeAPI.SetReadReceipts(on)
}
