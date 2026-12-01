package app

import (
	"context"
	"errors"
)

// The member's own profile and its contact permit (member-profile.md). Stubs: the red commit; the rules
// come with the fix.

// ErrNoPermit reports a contact that the member did not allow to be added from the space: no permit,
// an expired one, or one that is not the space's.
var ErrNoPermit = errors.New("app: no contact permit")

// ErrBadProfile reports a name or a picture that the profile record does not take.
var ErrBadProfile = errors.New("app: bad profile")

// SetOwnProfile sets this account's name and picture in every space (stub).
func (a *App) SetOwnProfile(ctx context.Context, name string, avatar []byte) error {
	return ErrRequest
}

// SetAllowContactFromSpaces turns the setting on or off (stub).
func (a *App) SetAllowContactFromSpaces(ctx context.Context, on bool) error {
	return ErrRequest
}

// AllowContactFromSpaces reports the setting (stub).
func (a *App) AllowContactFromSpaces() bool { return false }

// AddContactFromSpace adds a member of a space as a contact, when the member allowed it (stub).
func (a *App) AddContactFromSpace(groupID, node string) error { return ErrRequest }
