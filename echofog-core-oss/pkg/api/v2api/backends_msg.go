package v2api

import (
	"context"
	"sync"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// Messenger is the part of *app.App the protocol 2 chats, groups and files backends use (T11.3d).
// A test stands in for the app by embedding it and overriding the methods it needs.
type Messenger interface {
	// chats
	Conversations() ([]app.ConvEntry, error)
	ChatHistory(ctx context.Context, ref app.ChatRef, cursor string, limit int) (app.ChatPage, error)
	ChatThread(ctx context.Context, ref app.ChatRef, root, cursor string, limit int) (app.ChatPage, error)
	ChatPins(ctx context.Context, ref app.ChatRef) ([]convlog.Message, error)
	ChatSearch(ctx context.Context, ref *app.ChatRef, query, cursor string, limit int) (app.SearchPage, error)
	ChatMessage(ctx context.Context, ref app.ChatRef, id string) (convlog.Message, error)
	ChatSend(ctx context.Context, ref app.ChatRef, req app.SendReq) (convlog.Message, error)
	SendVoiceNote(ctx context.Context, ref app.ChatRef, ogg, levels []byte, replyTo, thread string) (convlog.Message, error)
	VoiceClip(ctx context.Context, ref app.ChatRef, msgID string) ([]byte, error)
	ChatEdit(ctx context.Context, ref app.ChatRef, id, text string) error
	ChatForward(ctx context.Context, src app.ChatRef, msgID string, dst app.ChatRef) (convlog.Message, error)
	ChatDelete(ctx context.Context, ref app.ChatRef, id string) error
	ChatReact(ctx context.Context, ref app.ChatRef, id, emoji string, on bool) error
	ChatPin(ctx context.Context, ref app.ChatRef, id string, on bool) error
	ChatPollSend(ctx context.Context, ref app.ChatRef, req app.PollReq) (convlog.Message, error)
	ChatPollVote(ctx context.Context, ref app.ChatRef, id string, choices []int) error
	ChatPollClose(ctx context.Context, ref app.ChatRef, id string) error
	ChatMarkRead(ctx context.Context, ref app.ChatRef, id string) error
	SubscribeChats(fn func(app.ConvChange)) (cancel func())
	SubscribeStates(fn func(app.MessageState)) (cancel func())
	NodeOfPeer(peer string) (string, bool)
	DMWritable(node string) bool
	ChatNotify(ref app.ChatRef) (string, error)
	SetChatNotify(ref app.ChatRef, mode string) error
	ChatFollow(ref app.ChatRef, root string, on bool) error
	ChatFollowing(ref app.ChatRef) ([]string, error)
	PixelWall(id string) (app.PixelWall, error)
	PixelPlace(ctx context.Context, id string, x, y, color int) error
	PixelSetup(ctx context.Context, id string, enabled bool, width, height, intervalSecs int) error
	PixelHistory(id string, from, limit int) ([]app.PixelFrame, int, error)
	PixelExport(id string, scale int, path string) error
	PixelClear(ctx context.Context, id, node string) error
	GroupAvatars(id string) ([]app.AvatarEntry, error)
	GroupAvatarPose(ctx context.Context, id string, slot int, img []byte) error
	LocalNotices(peer string) ([]app.LocalNotice, error)
	ChatMuteUntil(ref app.ChatRef, until int64) error
	ChatMutedUntil(ref app.ChatRef) (int64, error)
	SaveMessage(m app.SavedMessage) (app.SavedMessage, error)
	UnsaveMessage(id string) error
	ListSavedMessages() ([]app.SavedMessage, error)
	DraftPut(d app.Draft) error
	Drafts() ([]app.Draft, error)

	// groups
	CreateGroup(ctx context.Context, title, desc, kind string) (app.GroupInfo, error)
	Groups() ([]app.GroupInfo, error)
	GroupInfoOf(id string) (app.GroupInfo, error)
	LeaveGroup(ctx context.Context, id string) error
	GroupMembers(id string) ([]app.GroupMember, error)
	AddContactFromSpace(groupID, node string) error
	SetOwnProfile(ctx context.Context, name string, avatar []byte) error
	AllowContactFromSpaces() bool
	SetAllowContactFromSpaces(ctx context.Context, on bool) error
	GroupSetRole(ctx context.Context, id, node, role string) error
	GroupTransfer(ctx context.Context, id, node string) error
	GroupRemove(ctx context.Context, id, node string, ban bool) error
	ForgetGroup(id string) error
	GroupUnban(ctx context.Context, id, node string) error
	GroupBans(id string) ([]app.GroupBanned, error)
	GroupTimeout(ctx context.Context, id, node string, minutes int) error
	GroupRoles(id string) ([]app.GroupRole, error)
	GroupRoleSave(ctx context.Context, id string, r app.GroupRole) (app.GroupRole, error)
	GroupRoleRemove(ctx context.Context, id, role string) error
	GroupRights(id, channel string) (convlog.Rights, error)
	GroupTimeoutUntil(id string) (int64, error)
	GroupModerationLog(id string) ([]convlog.ModEntry, error)
	GroupChannels(id string) ([]convlog.Channel, error)
	GroupChannelSave(ctx context.Context, id string, s convlog.ChannelSpec) (convlog.Channel, error)
	GroupChannelRemove(ctx context.Context, id, ch string) error
	GroupChannelMove(ctx context.Context, id, ch string, index int) error
	GroupChannelPlace(ctx context.Context, id, ch, parent string) error
	GroupCategoriesSetup(ctx context.Context, id, text, voice string) ([]string, error)
	GroupMainChannel(id string) (convlog.Channel, error)
	GroupMainChannelSave(ctx context.Context, id string, s convlog.ChannelSpec) error
	GroupPhoto(ctx context.Context, id string, photo []byte) error
	UpdateGroup(ctx context.Context, id, name, desc string) error
	SetGroupLook(ctx context.Context, id, preset, fid string) error
	GroupLook(id string) (app.GroupLookInfo, error)
	PutGroupLookFile(ctx context.Context, group, name string, data []byte) (string, error)
	GetGroupLookFile(ctx context.Context, group, fid string) ([]byte, error)
	ChatThreads(ctx context.Context, ref app.ChatRef) ([]convlog.Message, error)
	ChatThreadTitle(ctx context.Context, ref app.ChatRef, root, title string) error
	GroupInviteCreate(ctx context.Context, id string, s app.InviteSpec) (app.GroupInvite, error)
	GroupInvites(id string) ([]app.GroupInvite, error)
	GroupQuickLink(id string) (string, bool, error)
	GroupInviteRevoke(ctx context.Context, id, nonce string) error
	GroupInviteContacts(ctx context.Context, id string, nodes []string, role string) (int, error)
	InspectGroupInvite(link string) (app.InvitePreview, error)
	JoinGroup(ctx context.Context, link string) (app.GroupInfo, error)
	GroupJoinRequests(id string) ([]app.JoinRequest, error)
	GroupJoinDecide(ctx context.Context, id, node string, accept bool) error
	RetryPendingJoins(ctx context.Context) int
	GroupVoice(id, channel string) ([]app.VoiceMember, error)
	GroupAddMember(ctx context.Context, id, node string) error
	GroupChannelStats(id string) (map[string]app.ChannelStat, error)
	GroupSnapshotExport(ctx context.Context, id, path, password string) error
	GroupSnapshotImport(ctx context.Context, path, password string) (app.GroupInfo, int, error)
	ExportAccount(ctx context.Context, path, password string) error
	ImportAccount(ctx context.Context, path, password string) (app.AccountImport, error)
	AccountInvites() (int, error)
	RevokeAccountInvites(ctx context.Context) (int, error)
	ImportAccountPlain(ctx context.Context, raw []byte) (app.AccountImport, error)
	SubscribeGroupEvents(fn func(app.GroupEvent)) (cancel func())
	ActiveGroupCall(group, room string) (app.GroupCallInfo, bool)

	// files
	OnFileTransfer(cb func(app.Transfer)) func()
	SendAlbum(ctx context.Context, peerHex string, paths []string, caption string) (convlog.Message, error)
	SendFile(ctx context.Context, peerHex, path string) (app.Transfer, error)
	SendGroupAlbum(ctx context.Context, group, channel, thread string, paths []string, caption string) ([]app.Transfer, error)
	SendGroupFile(ctx context.Context, group, channel, thread, path string) (app.Transfer, error)
	GroupClose(ctx context.Context, id string) error
	AcceptFile(id string) (app.Transfer, error)
	DeclineFile(id string) error
	CancelFile(id string) error
	GetFileTransfer(id string) (app.Transfer, error)
	ListFileTransfers(peerHex string) ([]app.Transfer, error)
	FileTransferPath(id string) (string, error)
	DownloadDir() string
}

var _ Messenger = (*app.App)(nil)

// NewMsgBackend is the backend over an app layer.
func NewMsgBackend(m Messenger) *MsgBackend { return &MsgBackend{app: m} }

// App is the app layer the backend stands on. The features of the facade that are not part of a domain
// interface (avatars, the pixel wall, the phone, the storage) reach it through this, not through a field.
func (b *MsgBackend) App() Messenger { return b.app }

// MsgBackend is the protocol 2 chats, groups and files backend: it turns what the app layer says
// into the DTOs the frontend knows. What the app layer cannot do yet answers ErrNotBuilt through the
// embedded pending backend.
type MsgBackend struct {
	PendingChat
	PendingGroup
	PendingFile
	app Messenger

	mu          sync.Mutex
	cancelConv  func()
	cancelState func()
	cancelGroup func()
	cancelFile  func()
	cancelRing  func()
}

// checkDoodle validates the optional drawing an outgoing message carries
// (docs/protocol/v2/doodles.md). Metadata without a doodle block is ordinary text and passes
// untouched. An edit (layer > 0) must name the original layer-0 message of the same chat, so a
// client cannot bury a layer under a message that is not a drawing. The original message is never
// changed here: a layer is a new message.
func (b *MsgBackend) checkDoodle(ctx context.Context, ref ChatRef, req SendRequest) error {
	d, ok, err := chatpb.ParseDoodleMetadata(req.Metadata)
	if err != nil {
		return err
	}
	if !ok || d.Layer == 0 {
		return nil
	}
	base, err := b.app.ChatMessage(ctx, AppRef(ref), d.Base)
	if err != nil || base.Deleted {
		return chatpb.ErrDoodleBase
	}
	root, ok, err := chatpb.ParseDoodleMetadata(base.Metadata)
	if err != nil || !ok || root.Layer != 0 {
		return chatpb.ErrDoodleBase
	}
	return nil
}
