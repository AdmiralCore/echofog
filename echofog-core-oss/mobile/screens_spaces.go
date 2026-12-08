package mobile

import "github.com/echofog/echofog-core/pkg/api/v2api"

// spaceMethods are the names of the desktop's screens of spaces (E19-2f), answered by the shared protocol 2
// backend. Not listed: what takes a password (DeleteGroup), a file or a path (E19-2e) and the calls (E19-2g).
func (i *instance) spaceMethods() map[string]any {
	b := i.msgs
	net := v2api.NewNetBackend(v2api.NetConfig{App: i.app, Link: func() v2api.LinkStatus { return i.keeper.Status() }})
	return map[string]any{
		"ListGroups":             b.ListGroups,
		"CreateGroup":            b.CreateGroup,
		"InspectGroupInvite":     b.InspectGroupInvite,
		"JoinGroup":              b.JoinGroup,
		"RetryPendingJoins":      b.RetryPendingJoins,
		"LeaveGroup":             b.LeaveGroup,
		"ForgetGroup":            b.ForgetGroup,
		"ListGroupMembers":       b.ListGroupMembers,
		"AddGroupMember":         b.AddGroupMember,
		"SetGroupRole":           b.SetGroupRole,
		"TransferGroupOwnership": b.TransferGroupOwnership,
		"RemoveGroupMember":      b.RemoveGroupMember,
		"UnbanGroupMember":       b.UnbanGroupMember,
		"GroupBans":              b.GroupBans,
		"GroupTimeout":           b.GroupTimeout,
		"GroupRoles":             b.GroupRoles,
		"GroupRoleSave":          b.GroupRoleSave,
		"GroupRoleRemove":        b.GroupRoleRemove,
		"GroupModerationLog":     b.GroupModerationLog,
		"GroupInvites":           b.GroupInvites,
		"GroupInviteCreate":      b.GroupInviteCreate,
		"GroupInviteRevoke":      b.GroupInviteRevoke,
		"GroupInviteContacts":    b.GroupInviteContacts,
		"GetGroupInvite":         b.GetGroupInvite,
		"GroupJoinRequests":      b.GroupJoinRequests,
		"GroupJoinDecide":        b.GroupJoinDecide,
		"SaveSpaceMeta":          b.SaveSpaceMeta,
		"GroupLook":              b.GroupLook,
		"SetGroupLook":           b.SetGroupLook,
		"GetGroupLookFile":       b.GetGroupLookFile,
		"ChatChannels":           b.ChatChannels,
		"ChatVoiceRoster": func(ref v2api.ChatRef, channel string) ([]v2api.VoiceMemberDTO, error) {
			return b.GroupVoice(ref.ID, channel)
		},
		"ChatChannelSave":     b.ChatChannelSave,
		"ChatChannelRemove":   b.ChatChannelRemove,
		"ChatChannelMove":     b.ChatChannelMove,
		"ChatChannelPlace":    b.ChatChannelPlace,
		"ChatCategoriesSetup": b.ChatCategoriesSetup,
		"ChatMainChannel":     b.ChatMainChannel,
		"ChatMainChannelSave": b.ChatMainChannelSave,
		"ChatGroupPhoto":      b.ChatGroupPhoto,
		"ChatThreads":         b.ChatThreads,
		"ChatThread":          b.ChatThread,
		"ChatThreadTitle":     b.ChatThreadTitle,
		"ChatFollow":          b.ChatFollow,
		"ChatFollowing":       b.ChatFollowing,
		"ChatAttachments":     b.ChatAttachments,
		"RevokeContactLink":   net.RevokeContactLink,
		// the own profile in the spaces, and who may add this account from them
		"SetOwnProfile":             b.SetOwnProfile,
		"AllowContactFromSpaces":    b.AllowContactFromSpaces,
		"SetAllowContactFromSpaces": b.SetAllowContactFromSpaces,
		"AddContactFromSpace":       b.AddContactFromSpace,
	}
}
