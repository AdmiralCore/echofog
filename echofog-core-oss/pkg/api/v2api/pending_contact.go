package v2api

import (
	"github.com/echofog/echofog-core/internal/services/contacts"
	"github.com/echofog/echofog-core/pkg/dto"
)

// PendingContact answers ErrNotBuilt for the contact domain until its protocol 2 backend is attached. One stub type
// per backend interface, so that a backend embeds the stubs of its own domain only (E19-2b).
type PendingContact struct{}

func (PendingContact) AcceptMessageRequest(peerID, alias string) error {
	return ErrNotBuilt
}

func (PendingContact) BanContact(peerID string) error {
	return ErrNotBuilt
}

func (PendingContact) BlockPeer(peerID string) error {
	return ErrNotBuilt
}

func (PendingContact) CanRing(peerID string) bool {
	return false
}

func (PendingContact) ContactSafety(peerID string) (dto.SafetyDTO, error) {
	return dto.SafetyDTO{}, ErrNotBuilt
}

func (PendingContact) SetContactVerified(peerID string, verified bool) error {
	return ErrNotBuilt
}

func (PendingContact) DeleteContact(peerID string) error {
	return ErrNotBuilt
}

func (PendingContact) DismissAllMessageRequests() (int, error) {
	return 0, ErrNotBuilt
}

func (PendingContact) DismissMessageRequest(peerID string) error {
	return ErrNotBuilt
}

func (PendingContact) GetBlockedPeers() ([]contacts.Blocked, error) {
	return nil, ErrNotBuilt
}

func (PendingContact) GetContacts() ([]dto.ContactDTO, error) {
	return nil, ErrNotBuilt
}

func (PendingContact) GetMessageRequests() ([]contacts.Request, error) {
	return nil, ErrNotBuilt
}

func (PendingContact) NewContact(contact dto.ContactDTO) error {
	return ErrNotBuilt
}

func (PendingContact) SetContactProfile(peerID, alias, avatarBase64 string) error {
	return ErrNotBuilt
}

func (PendingContact) UnblockPeer(peerID string) error {
	return ErrNotBuilt
}
