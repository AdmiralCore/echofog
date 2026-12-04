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
}

// ContactProfileView is the name and the picture (base64) a contact gave of itself.
type ContactProfileView struct {
	Name   string `json:"name"`
	Avatar string `json:"avatar,omitempty"`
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
	return ContactProfileView{Name: name, Avatar: base64.StdEncoding.EncodeToString(avatar)}, nil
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
