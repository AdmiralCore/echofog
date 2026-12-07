package main

import (
	api "github.com/echofog/echofog-core/pkg/api/node"
	"github.com/echofog/echofog-core/pkg/dto"
)

// A group is a space: its main chat, text channels (a ChatRef with Channel set) and voice rooms
// (a call in the room, which does not ring anybody).

// ChatChannels lists a group's channels and voice rooms, oldest first.
func (a *App) ChatChannels(ref api.ChatRef) ([]api.ChannelDTO, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.ChatChannels(ref)
}

// ChatVoiceRoster lists who is in a voice room of a group now (the live call book, never the log).
func (a *App) ChatVoiceRoster(ref api.ChatRef, channel string) ([]api.VoiceMemberDTO, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.GroupVoice(ref.ID, channel)
}

// ChatChannelSave creates a channel (spec.ID "") or changes one: name, topic, read-only.
func (a *App) ChatChannelSave(ref api.ChatRef, spec api.ChannelSpec) (api.ChannelDTO, error) {
	n := a.getAPI()
	if n == nil {
		return api.ChannelDTO{}, errNodeNotStarted
	}
	return n.ChatChannelSave(ref, spec)
}

// ChatChannelMove puts a channel at index among the channels of its kind.
func (a *App) ChatChannelMove(ref api.ChatRef, id string, index int) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.ChatChannelMove(ref, id, index)
}

// ChatThreads are a channel's messages with comments, the most recently active first.
func (a *App) ChatThreads(ref api.ChatRef) ([]api.ChatMessage, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.ChatThreads(ref)
}

// ChatThreadTitle names the thread under a message.
func (a *App) ChatThreadTitle(ref api.ChatRef, root, title string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.ChatThreadTitle(ref, root, title)
}

// ChatGroupPhoto sets a group's picture for every member ("" takes it away): base64 of a small
// JPEG, PNG or WebP.
func (a *App) ChatGroupPhoto(ref api.ChatRef, photoBase64 string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.ChatGroupPhoto(ref, photoBase64)
}

// ChatAttachments are a chat's media, files and links, newest first.
func (a *App) ChatAttachments(ref api.ChatRef) (api.ChatAttachments, error) {
	n := a.getAPI()
	if n == nil {
		return api.ChatAttachments{}, errNodeNotStarted
	}
	return n.ChatAttachments(ref)
}

// SetContactProfile renames a contact and sets the picture shown for it (on this device only).
func (a *App) SetContactProfile(peerID, alias, avatarBase64 string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.SetContactProfile(peerID, alias, avatarBase64)
}

// ContactSafety is the safety code of me and a contact, and whether it was marked as compared.
func (a *App) ContactSafety(peerID string) (dto.SafetyDTO, error) {
	n := a.getAPI()
	if n == nil {
		return dto.SafetyDTO{}, errNodeNotStarted
	}
	return n.ContactSafety(peerID)
}

// SetContactVerified marks (or unmarks) a contact's safety code as compared, on this device only.
func (a *App) SetContactVerified(peerID string, verified bool) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.SetContactVerified(peerID, verified)
}

// LeaveRoomCall says we left a voice room whose call others stay in.
func (a *App) LeaveRoomCall(groupID, room, callID string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.LeaveRoomCall(groupID, room, callID)
}

// ChatChannelRemove removes a channel.
func (a *App) ChatChannelRemove(ref api.ChatRef, id string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.ChatChannelRemove(ref, id)
}

// StartRoomCall joins a voice room: its call going on, or a new one.
func (a *App) StartRoomCall(groupID, room string) (api.GroupCall, error) {
	n := a.getAPI()
	if n == nil {
		return api.GroupCall{}, errNodeNotStarted
	}
	return n.StartRoomCall(groupID, room)
}

// KeepRoomCallAlive tells the members the room's call is still going; the UI calls it while in it.
func (a *App) KeepRoomCallAlive(groupID, room, callID, coordinator string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.KeepRoomCallAlive(groupID, room, callID, coordinator)
}

// EndRoomCall ends the room's call; call it when the last person leaves.
func (a *App) EndRoomCall(groupID, room, callID string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.EndRoomCall(groupID, room, callID)
}

// ChatMainChannel is the settings of a group's main channel.
func (a *App) ChatMainChannel(ref api.ChatRef) (api.ChannelDTO, error) {
	n := a.getAPI()
	if n == nil {
		return api.ChannelDTO{}, errNodeNotStarted
	}
	return n.ChatMainChannel(ref)
}

// ChatMainChannelSave changes the settings of a group's main channel: name, topic, read-only, slow
// mode, the channel the group opens on.
func (a *App) ChatMainChannelSave(ref api.ChatRef, spec api.ChannelSpec) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.ChatMainChannelSave(ref, spec)
}

// ChatChannelPlace puts a channel, a voice room or the main channel (id "") in a category.
func (a *App) ChatChannelPlace(ref api.ChatRef, id, parent string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.ChatChannelPlace(ref, id, parent)
}

// ChatCategoriesSetup turns a space's two default headings into categories it can rename, remove
// and fill with channels of either kind; it returns their ids, text then voice.
func (a *App) ChatCategoriesSetup(ref api.ChatRef, textName, voiceName string) ([]string, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.ChatCategoriesSetup(ref, textName, voiceName)
}

// SetOwnProfile hands the core the name and the picture of this account (base64 of a JPEG or WebP of at most
// 16 KiB, "" for none); the members of the spaces see them.
func (a *App) SetOwnProfile(name, avatarBase64 string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.SetOwnProfile(name, avatarBase64)
}

// AllowContactFromSpaces reports whether the members of the spaces may add this account as a contact.
func (a *App) AllowContactFromSpaces() (bool, error) {
	n := a.getAPI()
	if n == nil {
		return false, errNodeNotStarted
	}
	return n.AllowContactFromSpaces()
}

// SetAllowContactFromSpaces turns that setting on or off.
func (a *App) SetAllowContactFromSpaces(on bool) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.SetAllowContactFromSpaces(on)
}

// AddContactFromSpace adds a member of a space as a contact, when the member allowed it.
func (a *App) AddContactFromSpace(groupID, node string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.AddContactFromSpace(groupID, node)
}
