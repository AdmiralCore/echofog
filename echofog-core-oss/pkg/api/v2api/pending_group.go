package v2api

import ()

// PendingGroup answers ErrNotBuilt for the group domain until its protocol 2 backend is attached. One stub type
// per backend interface, so that a backend embeds the stubs of its own domain only (E19-2b).
type PendingGroup struct{}

func (PendingGroup) AddGroupMember(groupID, pubKeyHex string) error {
	return ErrNotBuilt
}

func (PendingGroup) ChatCategoriesSetup(ref ChatRef, textName, voiceName string) ([]string, error) {
	return nil, ErrNotBuilt
}

func (PendingGroup) ChatChannelMove(ref ChatRef, id string, index int) error {
	return ErrNotBuilt
}

func (PendingGroup) ChatChannelPlace(ref ChatRef, id, parent string) error {
	return ErrNotBuilt
}

func (PendingGroup) ChatChannelRemove(ref ChatRef, id string) error {
	return ErrNotBuilt
}

func (PendingGroup) ChatChannelSave(ref ChatRef, spec ChannelSpec) (ChannelDTO, error) {
	return ChannelDTO{}, ErrNotBuilt
}

func (PendingGroup) ChatChannels(ref ChatRef) ([]ChannelDTO, error) {
	return nil, ErrNotBuilt
}

func (PendingGroup) ChatGroupPhoto(ref ChatRef, photoBase64 string) error {
	return ErrNotBuilt
}

func (PendingGroup) ChatMainChannel(ref ChatRef) (ChannelDTO, error) {
	return ChannelDTO{}, ErrNotBuilt
}

func (PendingGroup) ChatMainChannelSave(ref ChatRef, spec ChannelSpec) error {
	return ErrNotBuilt
}

func (PendingGroup) ChatThreadTitle(ref ChatRef, root, title string) error {
	return ErrNotBuilt
}

func (PendingGroup) ChatThreads(ref ChatRef) ([]ChatMessage, error) {
	return nil, ErrNotBuilt
}

func (PendingGroup) CreateGroup(title, description, kind string) (GroupDTO, error) {
	return GroupDTO{}, ErrNotBuilt
}

func (PendingGroup) DeleteGroup(groupID string) error {
	return ErrNotBuilt
}

func (PendingGroup) GetGroupInvite(groupID string) (string, error) {
	return "", ErrNotBuilt
}

func (PendingGroup) GetGroupMessages(groupID string, limit int) ([]GroupMessageDTO, error) {
	return nil, ErrNotBuilt
}

func (PendingGroup) GroupInviteContacts(groupID string, peerIDs []string, role string) (int, error) {
	return 0, ErrNotBuilt
}

func (PendingGroup) GroupInviteCreate(groupID string, spec GroupInviteSpec) (GroupInviteDTO, error) {
	return GroupInviteDTO{}, ErrNotBuilt
}

func (PendingGroup) GroupInviteRevoke(groupID, nonce string) error {
	return ErrNotBuilt
}

func (PendingGroup) GroupInvites(groupID string) ([]GroupInviteDTO, error) {
	return nil, ErrNotBuilt
}

func (PendingGroup) GroupJoinDecide(groupID, peerID string, accept bool) error {
	return ErrNotBuilt
}

func (PendingGroup) GroupJoinRequests(groupID string) ([]GroupJoinRequestDTO, error) {
	return nil, ErrNotBuilt
}

func (PendingGroup) GroupModerationLog(groupID string) ([]GroupModEntry, error) {
	return nil, ErrNotBuilt
}

func (PendingGroup) GroupRoleRemove(groupID, roleID string) error {
	return ErrNotBuilt
}

func (PendingGroup) GroupRoleSave(groupID string, r GroupRoleDTO) (GroupRoleDTO, error) {
	return GroupRoleDTO{}, ErrNotBuilt
}

func (PendingGroup) GroupRoles(groupID string) ([]GroupRoleDTO, error) {
	return nil, ErrNotBuilt
}

func (PendingGroup) GroupSnapshotExport(groupID, path, password string) error {
	return ErrNotBuilt
}

func (PendingGroup) AccountInvites() (int, error)       { return 0, ErrNotBuilt }
func (PendingGroup) AccountInvitesRevoke() (int, error) { return 0, ErrNotBuilt }

func (PendingGroup) AccountExport(path, password string) error { return ErrNotBuilt }

func (PendingGroup) AccountApplyCopy(raw []byte) (AccountImportInfo, error) {
	return AccountImportInfo{}, ErrNotBuilt
}

func (PendingGroup) AccountImport(path, password string) (AccountImportInfo, error) {
	return AccountImportInfo{}, ErrNotBuilt
}

func (PendingGroup) GroupSnapshotImport(path, password string) (GroupSnapshotInfo, error) {
	return GroupSnapshotInfo{}, ErrNotBuilt
}

func (PendingGroup) GroupTimeout(groupID, memberID string, minutes int) error {
	return ErrNotBuilt
}

func (PendingGroup) InspectGroupInvite(text string) (GroupInvitePreview, error) {
	return GroupInvitePreview{}, ErrNotBuilt
}

func (PendingGroup) JoinGroup(invite string) (GroupDTO, error) {
	return GroupDTO{}, ErrNotBuilt
}

func (PendingGroup) LeaveGroup(groupID string) error {
	return ErrNotBuilt
}

func (PendingGroup) ListGroupMembers(groupID string) ([]GroupMemberDTO, error) {
	return nil, ErrNotBuilt
}

func (PendingGroup) ListGroups() ([]GroupDTO, error) {
	return nil, ErrNotBuilt
}

func (PendingGroup) RemoveGroupMember(groupID, memberID string, ban bool) error {
	return ErrNotBuilt
}

func (PendingGroup) RetryPendingJoins() (int, error) {
	return 0, ErrNotBuilt
}

func (PendingGroup) UnbanGroupMember(groupID, memberID string) error {
	return ErrNotBuilt
}

func (PendingGroup) GroupBans(groupID string) ([]string, error) {
	return nil, ErrNotBuilt
}

func (PendingGroup) SendGroupMessage(groupID, text string) (GroupMessageDTO, error) {
	return GroupMessageDTO{}, ErrNotBuilt
}

func (PendingGroup) SetGroupRole(groupID, memberID, role string) error {
	return ErrNotBuilt
}

func (PendingGroup) SubscribeGroupEvents(cb func(GroupEvent)) {
}

func (PendingGroup) TransferGroupOwnership(groupID, memberID string) error {
	return ErrNotBuilt
}

func (PendingGroup) SetOwnProfile(name, avatarBase64 string) error { return ErrNotBuilt }

func (PendingGroup) AllowContactFromSpaces() (bool, error) { return false, ErrNotBuilt }

func (PendingGroup) SetAllowContactFromSpaces(on bool) error { return ErrNotBuilt }

func (PendingGroup) AddContactFromSpace(groupID, node string) error {
	return ErrNotBuilt
}

func (PendingGroup) ForgetGroup(groupID string) error {
	return ErrNotBuilt
}

func (PendingGroup) SaveSpaceMeta(groupID, title, description string) error {
	return ErrNotBuilt
}

func (PendingGroup) SetGroupLook(groupID, preset, fid string) error { return ErrNotBuilt }

func (PendingGroup) GroupLook(groupID string) (GroupLookDTO, error) {
	return GroupLookDTO{}, ErrNotBuilt
}

func (PendingGroup) PutGroupLookFile(groupID, name, dataBase64 string) (string, error) {
	return "", ErrNotBuilt
}

func (PendingGroup) GetGroupLookFile(groupID, fid string) (string, error) {
	return "", ErrNotBuilt
}
