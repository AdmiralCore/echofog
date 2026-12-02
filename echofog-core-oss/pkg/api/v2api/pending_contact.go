package v2api

import (
	"github.com/echofog/echofog-core/internal/services/contacts"
	"github.com/echofog/echofog-core/pkg/dto"
)

// v2PendingContact answers ErrV2NotBuilt for the contact domain until its protocol 2 backend is attached. One stub type
// per backend interface, so that a backend embeds the stubs of its own domain only (E19-2b).
type v2PendingContact struct{}

func (v2PendingContact) AcceptMessageRequest(peerID, alias string) error {
	return ErrV2NotBuilt
}

func (v2PendingContact) BanContact(peerID string) error {
	return ErrV2NotBuilt
}

func (v2PendingContact) BlockPeer(peerID string) error {
	return ErrV2NotBuilt
}

func (v2PendingContact) CanRing(peerID string) bool {
	return false
}

func (v2PendingContact) DeleteContact(peerID string) error {
	return ErrV2NotBuilt
}

func (v2PendingContact) DismissMessageRequest(peerID string) error {
	return ErrV2NotBuilt
}

func (v2PendingContact) GetBlockedPeers() ([]contacts.Blocked, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingContact) GetContacts() ([]dto.ContactDTO, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingContact) GetMessageRequests() ([]contacts.Request, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingContact) NewContact(contact dto.ContactDTO) error {
	return ErrV2NotBuilt
}

func (v2PendingContact) SetContactProfile(peerID, alias, avatarBase64 string) error {
	return ErrV2NotBuilt
}

func (v2PendingContact) UnblockPeer(peerID string) error {
	return ErrV2NotBuilt
}
