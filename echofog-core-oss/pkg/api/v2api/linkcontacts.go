package v2api

import (
	"context"
	"encoding/base64"

	"github.com/echofog/echofog-core/internal/services/contacts"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// linkContactApp is the part of the app behind contacts by links and the profiles of contacts.
type linkContactApp interface {
	LinkRequests() ([]app.ConvEntry, error)
	RevokePublicLink(ctx context.Context) error
	ContactProfile(node string) (name string, avatar []byte, ok bool)
	ContactHidesPresence(node string) bool
	HidePresence() bool
	SetHidePresence(on bool) error
}

// ContactProfileView is the name and the picture (base64) a contact gave of itself.
type ContactProfileView struct {
	Name   string `json:"name"`
	Avatar string `json:"avatar,omitempty"`
	// HidesPresence: the contact asks not to be shown as online or last seen
	HidesPresence bool `json:"hidesPresence,omitempty"`
}

// GetLinkRequests lists those who wrote by the public link and wait among the new ones. They are
// message requests too: AcceptMessageRequest and DismissMessageRequest work on them. The notice
// "link-request" tells of a new one.
func (b *ContactBackend) GetLinkRequests() ([]contacts.Request, error) {
	a, ok := b.app.(linkContactApp)
	if !ok {
		return nil, ErrNotBuilt
	}
	list, err := a.LinkRequests()
	if err != nil {
		return nil, Err(err)
	}
	return requestsOf(list), nil
}

// GetContactProfile is the profile of a contact; an empty one when it gave none.
func (b *ContactBackend) GetContactProfile(peerID string) (ContactProfileView, error) {
	a, ok := b.app.(linkContactApp)
	if !ok {
		return ContactProfileView{}, ErrNotBuilt
	}
	name, avatar, _ := a.ContactProfile(peerID)
	return ContactProfileView{Name: name, Avatar: base64.StdEncoding.EncodeToString(avatar), HidesPresence: a.ContactHidesPresence(peerID)}, nil
}

// RevokePublicLink revokes the public link: the next GetContactLink has a new queue.
func (b *NetBackend) RevokePublicLink() error {
	a, ok := b.app.(linkContactApp)
	if !ok {
		return ErrNotBuilt
	}
	ctx, cancel := Ctx()
	defer cancel()
	return Err(a.RevokePublicLink(ctx))
}

// GetHidePresence is the setting "do not show my presence".
func (b *ContactBackend) GetHidePresence() (bool, error) {
	a, ok := b.app.(linkContactApp)
	if !ok {
		return false, ErrNotBuilt
	}
	return a.HidePresence(), nil
}

// SetHidePresence sets it; the contacts are told with the profile.
func (b *ContactBackend) SetHidePresence(on bool) error {
	a, ok := b.app.(linkContactApp)
	if !ok {
		return ErrNotBuilt
	}
	return Err(a.SetHidePresence(on))
}
