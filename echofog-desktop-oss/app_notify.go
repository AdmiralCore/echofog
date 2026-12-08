package main

import (
	"errors"

	api "github.com/echofog/echofog-core/pkg/api/node"
	dto "github.com/echofog/echofog-core/pkg/dto"
)

// errNotYourContact refuses a ban or a session reset for an ID that is not one of the user's contacts.
var errNotYourContact = errors.New("not one of your contacts")

// ownContact reports whether id is one of the user's contacts (an empty ID is none).
func ownContact(list []dto.ContactDTO, id string) bool {
	if id == "" {
		return false
	}
	for _, c := range list {
		if c.PeerID == id {
			return true
		}
	}
	return false
}

// requireOwnContact asks the node for the contacts and refuses an ID that is not one of them, before the node acts on it.
func requireOwnContact(n *api.NodeApi, id string) error {
	list, err := n.GetContacts()
	if err != nil {
		return err
	}
	if !ownContact(list, id) {
		return errNotYourContact
	}
	return nil
}

// The window's notification calls (WIRE-CHAT-NOTIFY-1, wiring inventory §4): what a chat's channel tells the user
// about, how long it is silenced, and whether a thread is followed. The settings are this device's.

// ChatNotify is what the chat's channel tells the user about: "all", "mentions" or "none".
func (a *App) ChatNotify(ref api.ChatRef) (string, error) {
	n := a.getAPI()
	if n == nil {
		return "", errNodeNotStarted
	}
	return n.ChatNotify(ref)
}

// SetChatNotify sets what the chat's channel tells the user about: "all", "mentions" or "none".
func (a *App) SetChatNotify(ref api.ChatRef, mode string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.SetChatNotify(ref, mode)
}

// ChatLocalNotices are the service lines of a chat that only this device shows.
func (a *App) ChatLocalNotices(ref api.ChatRef) ([]api.ChatLocalNotice, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.ChatLocalNotices(ref)
}

// ChatMutedUntil is the unix time until which the chat is silenced (0: not silenced).
func (a *App) ChatMutedUntil(ref api.ChatRef) (int64, error) {
	n := a.getAPI()
	if n == nil {
		return 0, errNodeNotStarted
	}
	return n.ChatMutedUntil(ref)
}

// SetChatMutedUntil silences the chat until the unix time given; 0 turns the sound back on.
func (a *App) SetChatMutedUntil(ref api.ChatRef, until int64) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.SetChatMutedUntil(ref, until)
}

// ChatFollow follows (on) or stops following a thread of the chat, by its root message.
func (a *App) ChatFollow(ref api.ChatRef, root string, on bool) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.ChatFollow(ref, root, on)
}

// GroupVoice is who is in a group's voice room (channel "" is the main one).
func (a *App) GroupVoice(groupID, channel string) ([]api.VoiceMemberDTO, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.GroupVoice(groupID, channel)
}

// BanContact bans one of the user's contacts by peer ID (wiring inventory §5); any other ID is refused.
func (a *App) BanContact(peerID string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	if err := requireOwnContact(n, peerID); err != nil {
		return err
	}
	return n.BanContact(peerID)
}

// ResetEncryptionSession starts a fresh encryption session with one of the user's contacts (wiring inventory §5).
func (a *App) ResetEncryptionSession(peerID string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	if err := requireOwnContact(n, peerID); err != nil {
		return err
	}
	return n.ResetEncryptionSession(peerID)
}

// ChatFollowing is the roots of the threads the chat follows (WIRE-CHAT-NOTIFY-1b).
func (a *App) ChatFollowing(ref api.ChatRef) ([]string, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.ChatFollowing(ref)
}
