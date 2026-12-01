package main

import (
	api "github.com/echofog/echofog-core/pkg/api/node"
	dto "github.com/echofog/echofog-core/pkg/dto"
)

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

// BanContact bans a contact by peer ID (wiring inventory §5: the window had no way to reach it).
func (a *App) BanContact(peerID string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.BanContact(peerID)
}

// ResetEncryptionSession starts a fresh encryption session with a peer (wiring inventory §5).
func (a *App) ResetEncryptionSession(peerID string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.ResetEncryptionSession(peerID)
}

// GetPeers is the peers this node sees now (wiring inventory §5); empty without a node.
func (a *App) GetPeers() []dto.PeerDTO {
	n := a.getAPI()
	if n == nil {
		return nil
	}
	return n.GetPeers()
}

// ChatFollowing is the roots of the threads the chat follows (WIRE-CHAT-NOTIFY-1b).
func (a *App) ChatFollowing(ref api.ChatRef) ([]string, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.ChatFollowing(ref)
}
