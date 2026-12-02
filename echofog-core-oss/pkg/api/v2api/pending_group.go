package v2api

import ()

// v2PendingGroup answers ErrV2NotBuilt for the group domain until its protocol 2 backend is attached. One stub type
// per backend interface, so that a backend embeds the stubs of its own domain only (E19-2b).
type v2PendingGroup struct{}

func (v2PendingGroup) AddGroupMember(groupID, pubKeyHex string) error {
	return ErrV2NotBuilt
}

func (v2PendingGroup) ChatCategoriesSetup(ref ChatRef, textName, voiceName string) ([]string, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingGroup) ChatChannelMove(ref ChatRef, id string, index int) error {
	return ErrV2NotBuilt
}

func (v2PendingGroup) ChatChannelPlace(ref ChatRef, id, parent string) error {
	return ErrV2NotBuilt
}

func (v2PendingGroup) ChatChannelRemove(ref ChatRef, id string) error {
	return ErrV2NotBuilt
}

func (v2PendingGroup) ChatChannelSave(ref ChatRef, spec ChannelSpec) (ChannelDTO, error) {
	return ChannelDTO{}, ErrV2NotBuilt
}

func (v2PendingGroup) ChatChannels(ref ChatRef) ([]ChannelDTO, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingGroup) ChatGroupPhoto(ref ChatRef, photoBase64 string) error {
	return ErrV2NotBuilt
}

func (v2PendingGroup) ChatMainChannel(ref ChatRef) (ChannelDTO, error) {
	return ChannelDTO{}, ErrV2NotBuilt
}

func (v2PendingGroup) ChatMainChannelSave(ref ChatRef, spec ChannelSpec) error {
	return ErrV2NotBuilt
}

func (v2PendingGroup) ChatThreadTitle(ref ChatRef, root, title string) error {
	return ErrV2NotBuilt
}

func (v2PendingGroup) ChatThreads(ref ChatRef) ([]ChatMessage, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingGroup) CreateGroup(title, description, kind string) (GroupDTO, error) {
	return GroupDTO{}, ErrV2NotBuilt
}

func (v2PendingGroup) DeleteGroup(groupID string) error {
	return ErrV2NotBuilt
}

func (v2PendingGroup) GetGroupInvite(groupID string) (string, error) {
	return "", ErrV2NotBuilt
}

func (v2PendingGroup) GetGroupMessages(groupID string, limit int) ([]GroupMessageDTO, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingGroup) GroupInviteContacts(groupID string, peerIDs []string, role string) (int, error) {
	return 0, ErrV2NotBuilt
}

func (v2PendingGroup) GroupInviteCreate(groupID string, spec GroupInviteSpec) (GroupInviteDTO, error) {
	return GroupInviteDTO{}, ErrV2NotBuilt
}

func (v2PendingGroup) GroupInviteRevoke(groupID, nonce string) error {
	return ErrV2NotBuilt
}

func (v2PendingGroup) GroupInvites(groupID string) ([]GroupInviteDTO, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingGroup) GroupJoinDecide(groupID, peerID string, accept bool) error {
	return ErrV2NotBuilt
}

func (v2PendingGroup) GroupJoinRequests(groupID string) ([]GroupJoinRequestDTO, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingGroup) GroupModerationLog(groupID string) ([]GroupModEntry, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingGroup) GroupRoleRemove(groupID, roleID string) error {
	return ErrV2NotBuilt
}

func (v2PendingGroup) GroupRoleSave(groupID string, r GroupRoleDTO) (GroupRoleDTO, error) {
	return GroupRoleDTO{}, ErrV2NotBuilt
}

func (v2PendingGroup) GroupRoles(groupID string) ([]GroupRoleDTO, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingGroup) GroupSnapshotExport(groupID, path, password string) error {
	return ErrV2NotBuilt
}

func (v2PendingGroup) GroupSnapshotImport(path, password string) (GroupSnapshotInfo, error) {
	return GroupSnapshotInfo{}, ErrV2NotBuilt
}

func (v2PendingGroup) GroupTimeout(groupID, memberID string, minutes int) error {
	return ErrV2NotBuilt
}

func (v2PendingGroup) InspectGroupInvite(text string) (GroupInvitePreview, error) {
	return GroupInvitePreview{}, ErrV2NotBuilt
}

func (v2PendingGroup) JoinGroup(invite string) (GroupDTO, error) {
	return GroupDTO{}, ErrV2NotBuilt
}

func (v2PendingGroup) LeaveGroup(groupID string) error {
	return ErrV2NotBuilt
}

func (v2PendingGroup) ListGroupMembers(groupID string) ([]GroupMemberDTO, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingGroup) ListGroups() ([]GroupDTO, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingGroup) RemoveGroupMember(groupID, memberID string, ban bool) error {
	return ErrV2NotBuilt
}

func (v2PendingGroup) RetryPendingJoins() (int, error) {
	return 0, ErrV2NotBuilt
}

func (v2PendingGroup) UnbanGroupMember(groupID, memberID string) error {
	return ErrV2NotBuilt
}

func (v2PendingGroup) GroupBans(groupID string) ([]string, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingGroup) SendGroupMessage(groupID, text string) (GroupMessageDTO, error) {
	return GroupMessageDTO{}, ErrV2NotBuilt
}

func (v2PendingGroup) SetGroupRole(groupID, memberID, role string) error {
	return ErrV2NotBuilt
}

func (v2PendingGroup) SubscribeGroupEvents(cb func(GroupEvent)) {
}

func (v2PendingGroup) TransferGroupOwnership(groupID, memberID string) error {
	return ErrV2NotBuilt
}
