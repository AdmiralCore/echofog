package node

import "github.com/echofog/echofog-core/internal/config"

// v1GroupBackend is the protocol 1 implementation of groupBackend: the code that used to sit in
// the NodeApi methods of this domain, moved here unchanged by T11.1c. The NodeApi methods below
// are one-line delegates.
type v1GroupBackend struct{ *NodeApi }

// groupDomain is the groups backend of this facade, chosen the same way as netDomain.
func (n *NodeApi) groupDomain() groupBackend {
	if n.backends.group != nil {
		return n.backends.group
	}
	if n.node != nil && n.node.Cfg != nil && n.node.Cfg.ProtocolOrDefault() == config.ProtocolV2 {
		return v2PendingBackend{}
	}
	return &v1GroupBackend{n}
}

func (n *NodeApi) AddGroupMember(groupID, pubKeyHex string) error {
	return n.groupDomain().AddGroupMember(groupID, pubKeyHex)
}

func (n *NodeApi) ChatCategoriesSetup(ref ChatRef, textName, voiceName string) ([]string, error) {
	return n.groupDomain().ChatCategoriesSetup(ref, textName, voiceName)
}

func (n *NodeApi) ChatChannelMove(ref ChatRef, id string, index int) error {
	return n.groupDomain().ChatChannelMove(ref, id, index)
}

func (n *NodeApi) ChatChannelPlace(ref ChatRef, id, parent string) error {
	return n.groupDomain().ChatChannelPlace(ref, id, parent)
}

func (n *NodeApi) ChatChannelRemove(ref ChatRef, id string) error {
	return n.groupDomain().ChatChannelRemove(ref, id)
}

func (n *NodeApi) ChatChannelSave(ref ChatRef, spec ChannelSpec) (ChannelDTO, error) {
	return n.groupDomain().ChatChannelSave(ref, spec)
}

func (n *NodeApi) ChatChannels(ref ChatRef) ([]ChannelDTO, error) {
	return n.groupDomain().ChatChannels(ref)
}

func (n *NodeApi) ChatGroupPhoto(ref ChatRef, photoBase64 string) error {
	return n.groupDomain().ChatGroupPhoto(ref, photoBase64)
}

func (n *NodeApi) ChatMainChannel(ref ChatRef) (ChannelDTO, error) {
	return n.groupDomain().ChatMainChannel(ref)
}

func (n *NodeApi) ChatMainChannelSave(ref ChatRef, spec ChannelSpec) error {
	return n.groupDomain().ChatMainChannelSave(ref, spec)
}

func (n *NodeApi) ChatThreadTitle(ref ChatRef, root, title string) error {
	return n.groupDomain().ChatThreadTitle(ref, root, title)
}

func (n *NodeApi) ChatThreads(ref ChatRef) ([]ChatMessage, error) {
	return n.groupDomain().ChatThreads(ref)
}

// SaveSpaceMeta changes the name and the description of a space for everybody in it; it takes the
// right to manage the group (protocol 2).
func (n *NodeApi) SaveSpaceMeta(groupID, title, description string) error {
	return n.groupDomain().SaveSpaceMeta(groupID, title, description)
}

// SetGroupLook publishes the look of a space for everybody in it: a preset the screen made (the core reads none
// of it, only the size and the right to change the description), and the file of the space that holds its
// picture or video ("" none). An empty preset takes the look away (protocol 2).
func (n *NodeApi) SetGroupLook(groupID, preset, fid string) error {
	return n.groupDomain().SetGroupLook(groupID, preset, fid)
}

// GroupLook is the look the space has; an empty Preset when it has none.
func (n *NodeApi) GroupLook(groupID string) (GroupLookDTO, error) {
	return n.groupDomain().GroupLook(groupID)
}

// PutGroupLookFile puts the picture or the video of a look (base64, at most 25 MB, checked by its signature) in
// the files of a space and gives its file id, which SetGroupLook names. It takes the right to publish the look.
func (n *NodeApi) PutGroupLookFile(groupID, name, dataBase64 string) (string, error) {
	return n.groupDomain().PutGroupLookFile(groupID, name, dataBase64)
}

// GetGroupLookFile gives the media (base64) of the look the space has now, if fid is its file; "" and no error:
// it has not arrived yet (it is asked for), the screen shows the look without it. Any other file: an error that
// says nothing more.
func (n *NodeApi) GetGroupLookFile(groupID, fid string) (string, error) {
	return n.groupDomain().GetGroupLookFile(groupID, fid)
}

func (n *NodeApi) CreateGroup(title, description, kind string) (GroupDTO, error) {
	return n.groupDomain().CreateGroup(title, description, kind)
}

func (n *NodeApi) DeleteGroup(groupID string) error {
	return n.groupDomain().DeleteGroup(groupID)
}

func (n *NodeApi) GetGroupInvite(groupID string) (string, error) {
	return n.groupDomain().GetGroupInvite(groupID)
}

func (n *NodeApi) GetGroupMessages(groupID string, limit int) ([]GroupMessageDTO, error) {
	return n.groupDomain().GetGroupMessages(groupID, limit)
}

func (n *NodeApi) GroupInviteContacts(groupID string, peerIDs []string, role string) (int, error) {
	return n.groupDomain().GroupInviteContacts(groupID, peerIDs, role)
}

func (n *NodeApi) GroupInviteCreate(groupID string, spec GroupInviteSpec) (GroupInviteDTO, error) {
	return n.groupDomain().GroupInviteCreate(groupID, spec)
}

func (n *NodeApi) GroupInviteRevoke(groupID, nonce string) error {
	return n.groupDomain().GroupInviteRevoke(groupID, nonce)
}

func (n *NodeApi) GroupInvites(groupID string) ([]GroupInviteDTO, error) {
	return n.groupDomain().GroupInvites(groupID)
}

func (n *NodeApi) GroupJoinDecide(groupID, peerID string, accept bool) error {
	return n.groupDomain().GroupJoinDecide(groupID, peerID, accept)
}

func (n *NodeApi) GroupJoinRequests(groupID string) ([]GroupJoinRequestDTO, error) {
	return n.groupDomain().GroupJoinRequests(groupID)
}

func (n *NodeApi) GroupModerationLog(groupID string) ([]GroupModEntry, error) {
	return n.groupDomain().GroupModerationLog(groupID)
}

func (n *NodeApi) GroupRoleRemove(groupID, roleID string) error {
	return n.groupDomain().GroupRoleRemove(groupID, roleID)
}

func (n *NodeApi) GroupRoleSave(groupID string, r GroupRoleDTO) (GroupRoleDTO, error) {
	return n.groupDomain().GroupRoleSave(groupID, r)
}

func (n *NodeApi) GroupRoles(groupID string) ([]GroupRoleDTO, error) {
	return n.groupDomain().GroupRoles(groupID)
}

func (n *NodeApi) GroupSnapshotExport(groupID, path, password string) error {
	return n.groupDomain().GroupSnapshotExport(groupID, path, password)
}

func (n *NodeApi) AccountInvites() (int, error) { return n.groupDomain().AccountInvites() }

func (n *NodeApi) AccountInvitesRevoke() (int, error) { return n.groupDomain().AccountInvitesRevoke() }

func (n *NodeApi) AccountExport(path, password string) error {
	return n.groupDomain().AccountExport(path, password)
}

func (n *NodeApi) AccountApplyCopy(raw []byte) (AccountImportInfo, error) {
	return n.groupDomain().AccountApplyCopy(raw)
}

func (n *NodeApi) AccountImport(path, password string) (AccountImportInfo, error) {
	return n.groupDomain().AccountImport(path, password)
}

func (n *NodeApi) GroupSnapshotImport(path, password string) (GroupSnapshotInfo, error) {
	return n.groupDomain().GroupSnapshotImport(path, password)
}

func (n *NodeApi) GroupTimeout(groupID, memberID string, minutes int) error {
	return n.groupDomain().GroupTimeout(groupID, memberID, minutes)
}

func (n *NodeApi) InspectGroupInvite(text string) (GroupInvitePreview, error) {
	return n.groupDomain().InspectGroupInvite(text)
}

func (n *NodeApi) JoinGroup(invite string) (GroupDTO, error) {
	return n.groupDomain().JoinGroup(invite)
}

func (n *NodeApi) LeaveGroup(groupID string) error {
	return n.groupDomain().LeaveGroup(groupID)
}

// SetOwnProfile sets the name and picture of this account in the spaces it is in; avatarBase64 is a
// JPEG or WebP of at most 16 KiB, "" for none (v2 only).
func (n *NodeApi) SetOwnProfile(name, avatarBase64 string) error {
	return n.groupDomain().SetOwnProfile(name, avatarBase64)
}

// AllowContactFromSpaces reports whether the members of the spaces may add this account as a contact.
func (n *NodeApi) AllowContactFromSpaces() (bool, error) {
	return n.groupDomain().AllowContactFromSpaces()
}

// SetAllowContactFromSpaces turns that setting on or off.
func (n *NodeApi) SetAllowContactFromSpaces(on bool) error {
	return n.groupDomain().SetAllowContactFromSpaces(on)
}

// AddContactFromSpace adds a member of a space as a contact when the member allowed it (v2 only).
func (n *NodeApi) AddContactFromSpace(groupID, node string) error {
	return n.groupDomain().AddContactFromSpace(groupID, node)
}

func (n *NodeApi) ListGroupMembers(groupID string) ([]GroupMemberDTO, error) {
	return n.groupDomain().ListGroupMembers(groupID)
}

func (n *NodeApi) ListGroups() ([]GroupDTO, error) {
	return n.groupDomain().ListGroups()
}

// RetryPendingJoins asks again to be let into every group that still waits for it, at most once a
// minute per group; it returns how many were asked.
func (n *NodeApi) RetryPendingJoins() (int, error) {
	return n.groupDomain().RetryPendingJoins()
}

func (n *NodeApi) RemoveGroupMember(groupID, memberID string, ban bool) error {
	return n.groupDomain().RemoveGroupMember(groupID, memberID, ban)
}

func (n *NodeApi) UnbanGroupMember(groupID, memberID string) error {
	return n.groupDomain().UnbanGroupMember(groupID, memberID)
}

func (n *NodeApi) GroupBans(groupID string) ([]string, error) {
	return n.groupDomain().GroupBans(groupID)
}

func (n *NodeApi) SendGroupMessage(groupID, text string) (GroupMessageDTO, error) {
	return n.groupDomain().SendGroupMessage(groupID, text)
}

func (n *NodeApi) SetGroupRole(groupID, memberID, role string) error {
	return n.groupDomain().SetGroupRole(groupID, memberID, role)
}

func (n *NodeApi) SubscribeGroupEvents(cb func(GroupEvent)) {
	n.v2m.rememberGroup(cb)
	n.groupDomain().SubscribeGroupEvents(cb)
}

func (n *NodeApi) TransferGroupOwnership(groupID, memberID string) error {
	return n.groupDomain().TransferGroupOwnership(groupID, memberID)
}

// ForgetGroup removes a space from the list. The protocol-1 groups do not keep an ended line to remove.
func (n *NodeApi) ForgetGroup(groupID string) error {
	return n.groupDomain().ForgetGroup(groupID)
}
