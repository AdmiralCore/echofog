package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	api "github.com/echofog/echofog-core/pkg/api/node"
	"github.com/echofog/echofog-core/pkg/dto"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

var errNodeNotStarted = errors.New("node not started")

func (a *App) CreateGroup(title string, description string, kind string) (api.GroupDTO, error) {
	n := a.getAPI()
	if n == nil {
		return api.GroupDTO{}, errNodeNotStarted
	}
	return n.CreateGroup(title, description, kind)
}

func (a *App) ListGroups() ([]api.GroupDTO, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.ListGroups()
}

func (a *App) GetGroupInvite(groupID string) (string, error) {
	n := a.getAPI()
	if n == nil {
		return "", errNodeNotStarted
	}
	return n.GetGroupInvite(groupID)
}

func (a *App) JoinGroup(invite string) (api.GroupDTO, error) {
	n := a.getAPI()
	if n == nil {
		return api.GroupDTO{}, errNodeNotStarted
	}
	return n.JoinGroup(invite)
}

func (a *App) AddGroupMember(groupID string, pubKeyHex string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.AddGroupMember(groupID, pubKeyHex)
}

// GroupRoles lists a group's roles, highest first: the built-in ones and its own.
func (a *App) GroupRoles(groupID string) ([]api.GroupRoleDTO, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.GroupRoles(groupID)
}

// GroupRoleSave defines a role of a group (r.ID "": a new one) or changes one.
func (a *App) GroupRoleSave(groupID string, r api.GroupRoleDTO) (api.GroupRoleDTO, error) {
	n := a.getAPI()
	if n == nil {
		return api.GroupRoleDTO{}, errNodeNotStarted
	}
	return n.GroupRoleSave(groupID, r)
}

// GroupRoleRemove removes a role the group defined; its members get the default role.
func (a *App) GroupRoleRemove(groupID, roleID string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.GroupRoleRemove(groupID, roleID)
}

// SetGroupRole gives a member a role: a built-in one (admin, moderator, member, restricted) or one
// the group defined.
func (a *App) SetGroupRole(groupID, memberID, role string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.SetGroupRole(groupID, memberID, role)
}

// RemoveGroupMember kicks a member out of the group, or bans them.
func (a *App) RemoveGroupMember(groupID, memberID string, ban bool) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.RemoveGroupMember(groupID, memberID, ban)
}

// UnbanGroupMember lifts a ban on an account of a group.
func (a *App) UnbanGroupMember(groupID, memberID string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.UnbanGroupMember(groupID, memberID)
}

// GroupBans lists the banned accounts of a group, to those who may ban.
func (a *App) GroupBans(groupID string) ([]string, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.GroupBans(groupID)
}

// LeaveGroup leaves the group and forgets it on this computer.
func (a *App) LeaveGroup(groupID string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.LeaveGroup(groupID)
}

// StartGroupCall tells the members that a call opens; the caller then joins it as coordinator.
func (a *App) StartGroupCall(groupID string) (api.GroupCall, error) {
	n := a.getAPI()
	if n == nil {
		return api.GroupCall{}, errNodeNotStarted
	}
	return n.StartGroupCall(groupID)
}

// ActiveGroupCall is the call that a member recently started in the group, or nil if there is none.
func (a *App) ActiveGroupCall(groupID string) *api.GroupCall {
	n := a.getAPI()
	if n == nil {
		return nil
	}
	if c, ok := n.ActiveGroupCall(groupID); ok {
		return &c
	}
	return nil
}

// KeepGroupCallAlive tells the group the call is still going; the UI calls it while in a group call.
func (a *App) KeepGroupCallAlive(groupID, callID, coordinator string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.KeepGroupCallAlive(groupID, callID, coordinator)
}

// TransferGroupOwnership hands the group to another member; the owner becomes an admin.
func (a *App) TransferGroupOwnership(groupID, memberID string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.TransferGroupOwnership(groupID, memberID)
}

// GroupInviteContacts sends contacts invitations to a group in their direct chats.
func (a *App) GroupInviteContacts(groupID string, peerIDs []string, role string) (int, error) {
	n := a.getAPI()
	if n == nil {
		return 0, errNodeNotStarted
	}
	return n.GroupInviteContacts(groupID, peerIDs, role)
}

// InspectGroupInvite reads a group invitation for its card without joining.
func (a *App) InspectGroupInvite(text string) (api.GroupInvitePreview, error) {
	n := a.getAPI()
	if n == nil {
		return api.GroupInvitePreview{}, errNodeNotStarted
	}
	return n.InspectGroupInvite(text)
}

// DeleteGroup removes the group for everybody. Only the owner can, and only with the app password:
// it cannot be undone, for anyone.
func (a *App) DeleteGroup(groupID, appPassword string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	if appPassword == "" {
		return errors.New("wrong app password")
	}
	// the same count of wrong passwords as the login (SEC-REST-1b)
	if err := a.loginWait(); err != nil {
		return err
	}
	// against the live node: the open profile's database is locked, a second open of it always failed (SEC-REST-1b)
	if err := n.VerifyPassword(appPassword); err != nil {
		a.pw.failed()
		slog.Warn("Group deletion refused: wrong app password")
		return errors.New("wrong app password")
	}
	a.pw.ok()
	return n.DeleteGroup(groupID)
}

// EndGroupCall tells the group that its call is over; call it when the last person leaves.
func (a *App) EndGroupCall(groupID, callID string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.EndGroupCall(groupID, callID)
}

func (a *App) ListGroupMembers(groupID string) ([]api.GroupMemberDTO, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.ListGroupMembers(groupID)
}

func (a *App) SendGroupMessage(groupID string, text string) (api.GroupMessageDTO, error) {
	n := a.getAPI()
	if n == nil {
		return api.GroupMessageDTO{}, errNodeNotStarted
	}
	return n.SendGroupMessage(groupID, text)
}

func (a *App) GetGroupMessages(groupID string, limit int) ([]api.GroupMessageDTO, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.GetGroupMessages(groupID, limit)
}

func (a *App) InviteToCall(pubKeyHex string) (map[string]string, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	inv, err := n.InviteToCall(pubKeyHex)
	if err != nil {
		return nil, err
	}
	return map[string]string{"callId": inv.CallID, "coordinator": inv.Coordinator, "messageId": inv.MessageID, "state": inv.State}, nil
}

func (a *App) GetSettings() (api.SettingsDTO, error) {
	n := a.getAPI()
	if n == nil {
		return api.SettingsDTO{}, errNodeNotStarted
	}
	return n.GetSettings()
}

func (a *App) SetSettings(s api.SettingsDTO) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.SetSettings(s)
}

func (a *App) emitIncomingCall(ctx context.Context, msg *dto.MessageDTO) {
	if msg == nil || msg.IsMine {
		return
	}
	callID, coordinator, ok := api.ParseCallInvite(msg.Text)
	if !ok {
		return
	}
	// a blocked peer, a stranger (unless everyone may call) or anybody when nobody may: no ring
	if n := a.getAPI(); n == nil || !n.CanRing(msg.SenderID) {
		return
	}
	event := "call:incoming"
	if time.Since(time.Unix(0, msg.Timestamp)) > ringWindow {
		// an invitation that waited (in a relay's mailbox, while we were away): the call is long
		// over, so it shows as missed rather than ringing
		event = "call:missed"
	}
	safeEventsEmit(ctx, event, map[string]interface{}{
		"callId":      callID,
		"coordinator": coordinator,
		"from":        msg.SenderID,
		"timestamp":   msg.Timestamp,
	})
}

// callEventOf is the event the frontend gets for a call invitation of the v2 layer (OnIncomingCall):
// the same name and fields as emitIncomingCall gives at protocol 1.
func callEventOf(c api.IncomingCall) (string, map[string]interface{}) {
	event := "call:incoming"
	if c.Missed {
		event = "call:missed"
	}
	if c.Elsewhere {
		event = "call:elsewhere"
	}
	return event, map[string]interface{}{
		"callId":      c.CallID,
		"coordinator": c.Coordinator,
		"from":        c.From,
		"timestamp":   c.Timestamp,
	}
}

// ringWindow is how old a call invitation may be and still ring (generous for clocks that differ).
const ringWindow = 2 * time.Minute

// PickAndSendGroupFile lets the user choose a file and posts it in the group, in a channel of a
// space ("" the main one) or in the thread under root ("" none): every member gets the offer and
// fetches the file from this computer. Nil without error: the dialog was closed.
func (a *App) PickAndSendGroupFile(groupID, channel, thread string) (*api.GroupMessageDTO, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	a.mu.RLock()
	ctx := a.ctx
	a.mu.RUnlock()
	path, err := runtime.OpenFileDialog(ctx, runtime.OpenDialogOptions{Title: "Send a file"})
	if err != nil || path == "" {
		return nil, err
	}
	m, err := n.SendGroupFile(groupID, channel, thread, path)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// A file dropped on the window goes by ticket: OfferDroppedFiles, SendPickedGroupFile (app_filetickets.go).

// GroupInvites lists a private group's invitations, the newest first.
func (a *App) GroupInvites(groupID string) ([]api.GroupInviteDTO, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.GroupInvites(groupID)
}

// GroupInviteCreate makes an invitation: how long it lets people in, how many, with which role.
func (a *App) GroupInviteCreate(groupID string, spec api.GroupInviteSpec) (api.GroupInviteDTO, error) {
	n := a.getAPI()
	if n == nil {
		return api.GroupInviteDTO{}, errNodeNotStarted
	}
	return n.GroupInviteCreate(groupID, spec)
}

// GroupInviteRevoke ends an invitation: nobody new comes in with it.
func (a *App) GroupInviteRevoke(groupID, nonce string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.GroupInviteRevoke(groupID, nonce)
}

// GroupTimeout keeps a member from writing for minutes (0 lifts it); the member stays in.
func (a *App) GroupTimeout(groupID, memberID string, minutes int) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.GroupTimeout(groupID, memberID, minutes)
}

// GroupModerationLog is what a group's members did to each other, the newest first.
func (a *App) GroupModerationLog(groupID string) ([]api.GroupModEntry, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.GroupModerationLog(groupID)
}

// GroupJoinRequests lists the requests to join a group waiting for a decision.
func (a *App) GroupJoinRequests(groupID string) ([]api.GroupJoinRequestDTO, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.GroupJoinRequests(groupID)
}

// GroupJoinDecide accepts a request to join (the newcomer is let in) or declines it.
func (a *App) GroupJoinDecide(groupID, peerID string, accept bool) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.GroupJoinDecide(groupID, peerID, accept)
}

// GroupFileSave asks where to save a group's file (.fogzip) and writes it there, sealed with
// password; it returns the path ("" when the dialog was cancelled).
func (a *App) GroupFileSave(groupID, title, password string) (string, error) {
	n := a.getAPI()
	if n == nil {
		return "", errNodeNotStarted
	}
	a.mu.RLock()
	ctx := a.ctx
	a.mu.RUnlock()
	path, err := runtime.SaveFileDialog(ctx, runtime.SaveDialogOptions{
		Title:           "Save the group to a file",
		DefaultFilename: safeFileName(title) + ".fogzip",
		Filters:         []runtime.FileFilter{{DisplayName: "EchoFog group (*.fogzip)", Pattern: "*.fogzip"}},
	})
	if err != nil || path == "" {
		return "", err
	}
	if !strings.HasSuffix(strings.ToLower(path), ".fogzip") {
		path += ".fogzip"
	}
	return path, n.GroupSnapshotExport(groupID, path, password)
}

// GroupFilePick asks for a group's file (.fogzip) to open; "" when the dialog was cancelled.
func (a *App) GroupFilePick() (string, error) {
	a.mu.RLock()
	ctx := a.ctx
	a.mu.RUnlock()
	return runtime.OpenFileDialog(ctx, runtime.OpenDialogOptions{
		Title:   "Open a group file",
		Filters: []runtime.FileFilter{{DisplayName: "EchoFog group (*.fogzip)", Pattern: "*.fogzip"}},
	})
}

// GroupFileOpen joins the group a file carries and takes its history in.
func (a *App) GroupFileOpen(path, password string) (api.GroupSnapshotInfo, error) {
	n := a.getAPI()
	if n == nil {
		return api.GroupSnapshotInfo{}, errNodeNotStarted
	}
	return n.GroupSnapshotImport(path, password)
}

// safeFileName keeps a title usable as a file name.
func safeFileName(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return '_'
		}
		return r
	}, strings.TrimSpace(s))
	if s == "" {
		return "group"
	}
	return s
}

// SaveSpaceMeta changes the name and the description of a space for everybody in it (manage group).
func (a *App) SaveSpaceMeta(groupID, title, description string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.SaveSpaceMeta(groupID, title, description)
}

// SetGroupLook publishes the look of a space for everybody in it (the right to change the description): a preset
// the screen made, and the file of the space that holds its picture or video ("" none). An empty preset takes the
// look away. The core reads none of the preset.
func (a *App) SetGroupLook(groupID, preset, fid string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.SetGroupLook(groupID, preset, fid)
}

// GroupLook is the look the space has; an empty Preset when it has none. The group event "look" says it changed.
func (a *App) GroupLook(groupID string) (api.GroupLookDTO, error) {
	n := a.getAPI()
	if n == nil {
		return api.GroupLookDTO{}, errNodeNotStarted
	}
	return n.GroupLook(groupID)
}

// PutGroupLookFile puts the picture or the video of a look (base64, at most 25 MB, a picture or a video by its
// signature) in the files of the space and gives its file id, which SetGroupLook names. It takes the right to
// publish the look.
func (a *App) PutGroupLookFile(groupID, name, dataBase64 string) (string, error) {
	n := a.getAPI()
	if n == nil {
		return "", errNodeNotStarted
	}
	return n.PutGroupLookFile(groupID, name, dataBase64)
}

// GetGroupLookFile gives the media (base64) of the look the space has now, only when fid is its file. "" and no
// error: it has not arrived yet (it is asked for), show the look without it. Any other file: an error.
func (a *App) GetGroupLookFile(groupID, fid string) (string, error) {
	n := a.getAPI()
	if n == nil {
		return "", errNodeNotStarted
	}
	return n.GetGroupLookFile(groupID, fid)
}

// ForgetGroup removes a space this node is not in from the list (an ended line, a request given up).
func (a *App) ForgetGroup(groupID string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.ForgetGroup(groupID)
}

// RetryPendingJoins asks again, from here, to be let into the spaces whose request is still waiting.
func (a *App) RetryPendingJoins() (int, error) {
	n := a.getAPI()
	if n == nil {
		return 0, errNodeNotStarted
	}
	return n.RetryPendingJoins()
}
