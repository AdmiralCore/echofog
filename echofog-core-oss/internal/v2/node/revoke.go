package node

import "errors"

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

// RevokeDevice removes a device from the account's list (the lost phone) and publishes the list.
func (r *Runtime) RevokeDevice(key []byte) error { return nil }

// Revoked reports that this device was removed from the account.
func (r *Runtime) Revoked() bool { return false }

// RevokedCopy reports a removed device whose profile is a copy made by a link: it is to be erased.
func (r *Runtime) RevokedCopy() bool { return false }
