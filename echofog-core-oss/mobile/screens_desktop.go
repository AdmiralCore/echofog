package mobile

import (
	"encoding/hex"
	"errors"
	"strings"

	"github.com/echofog/echofog-core/internal/services/contacts"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"github.com/echofog/echofog-core/pkg/dto"
)

// onlyProfile is the one profile of a phone: the account the host made.
const onlyProfile = "default"

// autoUnlockDTO and protocolDTO have the shapes of the desktop's AutoUnlock and GetProtocol.
type autoUnlockDTO struct {
	Profile  string `json:"profile"`
	Unlocked bool   `json:"unlocked"`
	Reason   string `json:"reason"`
	Error    string `json:"error"`
}

type protocolDTO struct {
	Running int  `json:"running"`
	Next    int  `json:"next"`
	Blocked bool `json:"blocked"`
}

var (
	errProfile   = errors.New("На телефоне один профиль")
	errAliasName = errors.New("Введите имя контакта")
)

// loginMethods are what the login screens call. The account is made and sealed by the host
// (docs/design/android-client.md), so the page opens it without a password: Register, Recover, Login, Lock
// and Logout are not listed.
func (i *instance) loginMethods() map[string]any {
	pub, _ := v2api.AccountPub(i.account.Public())
	return map[string]any{
		"GetProfiles": func() []string { return []string{onlyProfile} },
		"SelectProfile": func(name string) error {
			if name != onlyProfile {
				return errProfile
			}
			return nil
		},
		"IsRegistered": func() bool { return true },
		"AutoUnlock":   func() autoUnlockDTO { return autoUnlockDTO{Profile: onlyProfile, Unlocked: true} },
		"StartNode":    func() error { return nil }, // the host started it
		"GetMyPubKey":  func() string { return hex.EncodeToString(pub[:]) },
		"GetMyID": func() string {
			id := types.PeerPubKeyToID(types.PeerPublicKey(pub))
			return hex.EncodeToString(id[:])
		},
		"GetProtocol": func() protocolDTO { return protocolDTO{Running: 2, Next: 2} },
	}
}

// chatMethods are the network, contact and direct chat names, answered by the shared protocol 2 backends.
func (i *instance) chatMethods() map[string]any {
	net := v2api.NewNetBackend(v2api.NetConfig{App: i.app, Link: func() v2api.LinkStatus { return i.keeper.Status() }})
	people := v2api.NewContactBackend(i.app)
	chats := i.msgs
	return map[string]any{
		"GetNetworkStatus": func() map[string]any {
			s := net.GetNetworkStats()
			status := "OFFLINE"
			if s.Online {
				status = "ONLINE"
			}
			return map[string]any{"peerCount": s.ConnectedPeers, "bytesRx": s.BytesRx, "bytesTx": s.BytesTx,
				"status": status, "state": s.State, "reason": s.Reason, "sessions": s.Sessions}
		},
		"GetAccessStatus":   net.GetAccessStatus,
		"GetDeviceState":    net.GetDeviceState,
		"GetDevices":        net.GetDevices,
		"LinkDeviceScan":    net.LinkDeviceScan,
		"LinkDeviceConfirm": net.LinkDeviceConfirm,
		"MakeDevicePrimary": net.MakeDevicePrimary,
		"TakeOverAccount":   net.TakeOverAccount,
		"RevokeDevice":      net.RevokeDevice,
		"WipeRevokedDevice": i.wipeRevoked,
		"ParseInvite":       net.ParseInvite,
		"JoinInvite":        net.JoinInvite,
		"GetContactLink":    net.GetContactLink,
		"GetContacts":       people.GetContacts,
		"AddContactByKey":   func(link, alias string) (dto.ContactDTO, error) { return addContact(net, people, link, alias) },
		"DeleteContact":     people.DeleteContact,
		"SetContactProfile": func(peerID, alias, avatar string) error {
			return people.SetContactProfile(peerID, alias, avatar)
		},
		"ContactSafety":         people.ContactSafety,
		"SetContactVerified":    people.SetContactVerified,
		"BlockPeer":             people.BlockPeer,
		"UnblockPeer":           people.UnblockPeer,
		"GetBlockedPeers":       func() ([]contacts.Blocked, error) { return people.GetBlockedPeers() },
		"AcceptMessageRequest":  people.AcceptMessageRequest,
		"DismissMessageRequest": people.DismissMessageRequest,
		"ChatList":              chats.ChatRows,
		"ChatHistory":           chats.ChatHistory,
		"ChatMessage":           chats.ChatMessage,
		"ChatSend":              chats.ChatSend,
		"ChatSendVoice":         chats.ChatSendVoice,
		"ChatVoiceClip":         chats.ChatVoiceClip,
		"SetVoiceAutoDownload":  i.app.SetVoiceAutoDownload,
		"ChatMarkRead":          chats.ChatMarkRead,
		"ChatNotify":            chats.ChatNotify,
		"SetChatNotify":         chats.SetChatNotify,
		"ChatMutedUntil":        chats.ChatMutedUntil,
		"ChatLocalNotices":      chats.ChatLocalNotices,
		"SetChatMutedUntil":     chats.SetChatMutedUntil,
		"NoticeShowText":        func() bool { return i.app.NoticeShowText() },
		"SetNoticeShowText":     i.app.SetNoticeShowText,
		"GetReadReceipts":       func() bool { return i.app.ReadReceipts() },
		"SetReadReceipts":       i.app.SetReadReceipts,
		"ChatEdit":              chats.ChatEdit,
		"ChatDelete":            chats.ChatDelete,
		"ChatReact":             chats.ChatReact,
		"ChatPin":               chats.ChatPin,
		"ChatPins":              chats.ChatPins,
		"ChatPollSend":          chats.ChatPollSend,
		"ChatPollVote":          chats.ChatPollVote,
		"ChatPollClose":         chats.ChatPollClose,
		"ChatSearch":            chats.ChatSearch,
		"ChatForward":           chats.ChatForward,
		"ChatDraftPut":          chats.ChatDraftPut,
		"ChatDrafts":            chats.ChatDrafts,
	}
}

// addContact is the desktop's AddContactByKey on protocol 2 (echofog-desktop-oss/app_contacts.go): the
// contact is named by the node ID of the link.
func addContact(net *v2api.NetBackend, people *v2api.ContactBackend, text, alias string) (dto.ContactDTO, error) {
	text, alias = strings.TrimSpace(text), strings.TrimSpace(alias)
	if alias == "" {
		return dto.ContactDTO{}, errAliasName
	}
	// a text that does not read as a link is refused by NewContact, which says why
	info, _ := net.ParseInvite(text)
	if err := people.NewContact(dto.ContactDTO{PeerID: info.PeerID, PubKey: text, Alias: alias}); err != nil {
		return dto.ContactDTO{}, err
	}
	return dto.ContactDTO{PeerID: info.PeerID, PubKey: info.PeerID, Alias: alias}, nil
}
