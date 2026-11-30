package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	api "github.com/echofog/echofog-core/pkg/api/node"
	"github.com/echofog/echofog-core/pkg/dto"
)

// linkContacts is the part of the core that adds a contact by a link (protocol 2).
type linkContacts interface {
	ParseInvite(link string) (api.InviteInfo, error)
	NewContact(c dto.ContactDTO) error
}

// addContactByLink hands the link to the core as it was typed (its card is base64, so the case
// matters). The contact is named by the node ID of the link.
func addContactByLink(core linkContacts, text, alias string) (dto.ContactDTO, error) {
	text, alias = strings.TrimSpace(text), strings.TrimSpace(alias)
	if alias == "" {
		return dto.ContactDTO{}, errors.New("enter a name for the contact")
	}
	// A text that does not read as a link is refused by NewContact, which says why.
	info, _ := core.ParseInvite(text)
	if err := core.NewContact(dto.ContactDTO{PeerID: info.PeerID, PubKey: text, Alias: alias}); err != nil {
		return dto.ContactDTO{}, err
	}
	return dto.ContactDTO{PeerID: info.PeerID, PubKey: info.PeerID, Alias: alias}, nil
}

// AddContactByKey saves a contact from what the other person shared. On protocol 1 that is the
// public key (64 hex characters): the peer ID is derived from it, so a mistyped key cannot point at
// someone else. On protocol 2 it is an EchoFog link; the core refuses a bare key.
func (a *App) AddContactByKey(pubKeyHex string, alias string) (dto.ContactDTO, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return dto.ContactDTO{}, errors.New("node not started")
	}
	if nodeAPI.GetProtocol() == 2 {
		c, err := addContactByLink(nodeAPI, pubKeyHex, alias)
		a.emitErrorScreen(err)
		return c, err
	}
	pubKeyHex = strings.ToLower(strings.TrimSpace(pubKeyHex))
	key, err := hex.DecodeString(pubKeyHex)
	if err != nil || len(key) != 32 {
		return dto.ContactDTO{}, errors.New("a contact key is 64 hexadecimal characters")
	}
	if pubKeyHex == nodeAPI.GetMyPubKey() {
		return dto.ContactDTO{}, errors.New("this is your own key")
	}
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return dto.ContactDTO{}, errors.New("enter a name for the contact")
	}
	id := sha256.Sum256(key)
	c := dto.ContactDTO{PeerID: hex.EncodeToString(id[:]), PubKey: pubKeyHex, Alias: alias}
	if err := nodeAPI.NewContact(c); err != nil {
		return dto.ContactDTO{}, err
	}
	return c, nil
}
