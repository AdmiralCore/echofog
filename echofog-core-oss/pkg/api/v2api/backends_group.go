package v2api

import (
	"encoding/base64"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// The protocol 2 groups and channels domain (T11.3d): the methods of groupBackend over the app layer.
// The DTOs are the ones the frontend knows; people are named by the node ID. What the app layer has no
// counterpart for (the snapshot file, adding a member by key, deleting a group for everybody) stays
// ErrNotBuilt through the embedded pending backend.

// kind names of v1 for the kinds of the app layer.
func v1Kind(k string) string {
	switch k {
	case app.GroupChannel:
		return "channel"
	case app.GroupOpen:
		return "swarm"
	}
	return "group"
}

func appKind(k string) string {
	switch k {
	case "channel":
		return app.GroupChannel
	case "swarm", "open":
		return app.GroupOpen
	case "", "group", "private":
		return app.GroupPrivate
	}
	return k // the app refuses it
}

// groupDTO is a group's line. The creator is the owner the log names; a group whose roster the log has
// not brought yet shows none.
func (b *MsgBackend) groupDTO(g app.GroupInfo) GroupDTO {
	out := GroupDTO{ID: g.ID, Title: g.Title, Description: g.Description, Kind: v1Kind(g.Kind), CreatedAt: g.Created,
		Members: g.Members, MyRole: g.Role, Closed: g.Closed,
		PendingUntil: g.PendingUntil, PendingExpired: g.PendingExpired, Ended: g.Ended}
	if g.Closed {
		out.ReadOnly = true // an archive: read, nothing else
	}
	if g.Pending {
		return out
	}
	if r, err := b.app.GroupRights(g.ID, ""); err == nil && r.Member && !r.Send {
		out.ReadOnly = true
	}
	if ms, err := b.app.GroupMembers(g.ID); err == nil {
		for _, m := range ms {
			if m.Owner {
				out.Creator = m.Node
				break
			}
		}
	}
	return out
}

func (b *MsgBackend) CreateGroup(title, description, kind string) (GroupDTO, error) {
	ctx, cancel := Ctx()
	defer cancel()
	g, err := b.app.CreateGroup(ctx, title, description, appKind(kind))
	if err != nil {
		return GroupDTO{}, Err(err)
	}
	return b.groupDTO(g), nil
}

// DeleteGroup closes the group for everybody (the owner only). The members keep an archive to read; the
// copies they hold do not go away.
func (b *MsgBackend) DeleteGroup(groupID string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.GroupClose(ctx, groupID))
}

func (b *MsgBackend) SaveSpaceMeta(groupID, title, description string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.UpdateGroup(ctx, groupID, title, description))
}

// SetGroupLook publishes the look of a space for everybody in it; the right is the one to change the
// description. The preset is not read here, the screen parses it.
func (b *MsgBackend) SetGroupLook(groupID, preset, fid string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.SetGroupLook(ctx, groupID, preset, fid))
}

// GroupLook is the look the log of a space gives it; an empty Preset when it has none.
func (b *MsgBackend) GroupLook(groupID string) (GroupLookDTO, error) {
	l, err := b.app.GroupLook(groupID)
	if err != nil {
		return GroupLookDTO{}, Err(err)
	}
	return GroupLookDTO{Preset: l.Preset, Fid: l.Fid, By: l.By, At: l.At}, nil
}

// PutGroupLookFile puts the media of a look in the files of the space; the bytes come as base64 and are checked
// by the app layer (size, signature, the right to publish the look).
func (b *MsgBackend) PutGroupLookFile(groupID, name, dataBase64 string) (string, error) {
	// base64 of the largest media; checked before the decoding allocates anything
	if len(dataBase64) > base64.StdEncoding.EncodedLen(app.MaxLookFile) {
		return "", Err(app.ErrFileTooLarge)
	}
	data, err := base64.StdEncoding.DecodeString(dataBase64)
	if err != nil {
		return "", Err(app.ErrBadFile)
	}
	ctx, cancel := Ctx()
	defer cancel()
	fid, err := b.app.PutGroupLookFile(ctx, groupID, name, data)
	return fid, Err(err)
}

// GetGroupLookFile gives the media of the current look of the space as base64; "" and no error: not here yet.
func (b *MsgBackend) GetGroupLookFile(groupID, fid string) (string, error) {
	ctx, cancel := Ctx()
	defer cancel()
	data, err := b.app.GetGroupLookFile(ctx, groupID, fid)
	if err != nil {
		return "", Err(err)
	}
	return base64.StdEncoding.EncodeToString(data), nil
}

func (b *MsgBackend) ListGroups() ([]GroupDTO, error) {
	gs, err := b.app.Groups()
	if err != nil {
		return nil, Err(err)
	}
	out := make([]GroupDTO, 0, len(gs))
	for _, g := range gs {
		out = append(out, b.groupDTO(g))
	}
	return out, nil
}

func (b *MsgBackend) JoinGroup(invite string) (GroupDTO, error) {
	ctx, cancel := Ctx()
	defer cancel()
	g, err := b.app.JoinGroup(ctx, invite)
	if err != nil {
		return GroupDTO{}, Err(err)
	}
	return b.groupDTO(g), nil
}

func (b *MsgBackend) RetryPendingJoins() (int, error) {
	ctx, cancel := Ctx()
	defer cancel()
	return b.app.RetryPendingJoins(ctx), nil
}

func (b *MsgBackend) LeaveGroup(groupID string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.LeaveGroup(ctx, groupID))
}

// ---- members and roles -----------------------------------------------------------------------------------------

// myStanding is what I am in a group: my rank and the permissions of my role.
type myStanding struct {
	rank  int
	perms uint32
	owner bool
	roles []app.GroupRole
}

func (b *MsgBackend) standing(groupID string, ms []app.GroupMember) myStanding {
	var st myStanding
	roles, _ := b.app.GroupRoles(groupID)
	st.roles = roles
	for _, m := range ms {
		if !m.Self {
			continue
		}
		st.rank, st.owner = m.Rank, m.Owner
		if m.Owner {
			st.perms = convlog.PermAll
			return st
		}
		for _, r := range roles {
			if r.ID == m.Role {
				st.perms = r.Perms
			}
		}
	}
	return st
}

// SetOwnProfile publishes this account's name and picture in every space it is in.
func (b *MsgBackend) SetOwnProfile(name, avatarBase64 string) error {
	var avatar []byte
	if avatarBase64 != "" {
		raw, err := base64.StdEncoding.DecodeString(avatarBase64)
		if err != nil {
			return Err(app.ErrBadProfile)
		}
		avatar = raw
	}
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.SetOwnProfile(ctx, name, avatar))
}

// AllowContactFromSpaces reports whether the members of the spaces may add this account as a contact.
func (b *MsgBackend) AllowContactFromSpaces() (bool, error) {
	return b.app.AllowContactFromSpaces(), nil
}

// SetAllowContactFromSpaces turns that setting on or off.
func (b *MsgBackend) SetAllowContactFromSpaces(on bool) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.SetAllowContactFromSpaces(ctx, on))
}

func (b *MsgBackend) AddContactFromSpace(groupID, node string) error {
	return Err(b.app.AddContactFromSpace(groupID, node))
}

func (b *MsgBackend) ListGroupMembers(groupID string) ([]GroupMemberDTO, error) {
	ms, err := b.app.GroupMembers(groupID)
	if err != nil {
		return nil, Err(err)
	}
	st := b.standing(groupID, ms)
	color := map[string]uint32{}
	for _, r := range st.roles {
		color[r.ID] = r.Color
	}
	out := make([]GroupMemberDTO, 0, len(ms))
	for _, m := range ms {
		d := GroupMemberDTO{PeerID: m.Node, Role: m.Role, RoleTitle: m.Title, RoleColor: color[m.Role], IsMe: m.Self, Online: m.Online || m.Self,
			Timeout: m.Timeout, Name: m.Name, CanAddContact: m.CanAddContact, Forked: m.Forked, HidesPresence: m.HidesPresence}
		if len(m.Avatar) > 0 {
			d.Avatar = pictureDataURL(m.Avatar)
		}
		below := !m.Self && !m.Owner && m.Rank < st.rank
		d.CanKick = below && st.perms&convlog.PermKick != 0
		d.CanBan = below && st.perms&convlog.PermBan != 0
		d.CanTimeout = d.CanKick
		if below && st.perms&convlog.PermManageRoles != 0 {
			for _, r := range st.roles {
				if r.Rank < st.rank && r.ID != "owner" {
					d.Roles = append(d.Roles, r.ID)
				}
			}
		}
		out = append(out, d)
	}
	return out, nil
}

func (b *MsgBackend) SetGroupRole(groupID, memberID, role string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.GroupSetRole(ctx, groupID, memberID, role))
}

func (b *MsgBackend) TransferGroupOwnership(groupID, memberID string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.GroupTransfer(ctx, groupID, memberID))
}

func (b *MsgBackend) RemoveGroupMember(groupID, memberID string, ban bool) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.GroupRemove(ctx, groupID, memberID, ban))
}

func (b *MsgBackend) UnbanGroupMember(groupID, memberID string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.GroupUnban(ctx, groupID, memberID))
}

func (b *MsgBackend) GroupBans(groupID string) ([]string, error) {
	bans, err := b.app.GroupBans(groupID)
	if err != nil {
		return nil, Err(err)
	}
	out := make([]string, 0, len(bans))
	for _, x := range bans {
		out = append(out, x.Node)
	}
	return out, nil
}

func (b *MsgBackend) GroupTimeout(groupID, memberID string, minutes int) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.GroupTimeout(ctx, groupID, memberID, minutes))
}

func (b *MsgBackend) roleDTO(r app.GroupRole, st myStanding, count map[string]int) GroupRoleDTO {
	d := GroupRoleDTO{ID: r.ID, Title: r.Title, Color: r.Color, Rank: r.Rank, Perms: r.Perms, Builtin: r.Builtin, Members: count[r.ID]}
	d.CanEdit = st.perms&convlog.PermManageRoles != 0 && r.Rank < st.rank
	d.CanRemove = d.CanEdit && !r.Builtin
	return d
}

func (b *MsgBackend) GroupRoles(groupID string) ([]GroupRoleDTO, error) {
	roles, err := b.app.GroupRoles(groupID)
	if err != nil {
		return nil, Err(err)
	}
	ms, _ := b.app.GroupMembers(groupID)
	st := b.standing(groupID, ms)
	count := map[string]int{}
	for _, m := range ms {
		count[m.Role]++
	}
	out := make([]GroupRoleDTO, 0, len(roles))
	for _, r := range roles {
		out = append(out, b.roleDTO(r, st, count))
	}
	return out, nil
}

func (b *MsgBackend) GroupRoleSave(groupID string, r GroupRoleDTO) (GroupRoleDTO, error) {
	ctx, cancel := Ctx()
	defer cancel()
	saved, err := b.app.GroupRoleSave(ctx, groupID, app.GroupRole{ID: r.ID, Title: r.Title, Color: r.Color, Rank: r.Rank, Perms: r.Perms})
	if err != nil {
		return GroupRoleDTO{}, Err(err)
	}
	ms, _ := b.app.GroupMembers(groupID)
	st := b.standing(groupID, ms)
	count := map[string]int{}
	for _, m := range ms {
		count[m.Role]++
	}
	return b.roleDTO(saved, st, count), nil
}

func (b *MsgBackend) GroupRoleRemove(groupID, roleID string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.GroupRoleRemove(ctx, groupID, roleID))
}

func (b *MsgBackend) GroupModerationLog(groupID string) ([]GroupModEntry, error) {
	log, err := b.app.GroupModerationLog(groupID)
	if err != nil {
		return nil, Err(err)
	}
	p := b.names()
	out := make([]GroupModEntry, 0, len(log))
	for _, e := range log {
		e.Actor, e.Target = p.of(e.Actor), p.of(e.Target)
		out = append(out, e)
	}
	return out, nil
}

// ---- invitations and requests ---------------------------------------------------------------------------------

func (b *MsgBackend) inviteDTO(i app.GroupInvite, canRevoke bool, p *peerNames) GroupInviteDTO {
	state := "active"
	switch {
	case i.Revoked:
		state = "revoked"
	case i.Uses > 0 && i.Used >= i.Uses:
		state = "used"
	case i.Exp > 0 && i.Exp <= time.Now().Unix():
		state = "expired"
	}
	mine := i.Link != ""
	return GroupInviteDTO{N: i.Nonce, Label: i.Label, Exp: i.Exp, Uses: i.Uses, Used: i.Used, Role: i.Role, Approval: i.Approval,
		Issuer: p.of(i.Issuer), Mine: mine, State: state, Link: i.Link, WebLink: i.Web, CanRevoke: mine || canRevoke}
}

func (b *MsgBackend) GroupInviteCreate(groupID string, spec GroupInviteSpec) (GroupInviteDTO, error) {
	ctx, cancel := Ctx()
	defer cancel()
	i, err := b.app.GroupInviteCreate(ctx, groupID, app.InviteSpec{TTL: time.Duration(spec.Hours) * time.Hour, Uses: spec.Uses,
		Role: spec.Role, Label: spec.Label, Approval: spec.Approval})
	if err != nil {
		return GroupInviteDTO{}, Err(err)
	}
	return b.inviteDTO(i, true, b.names()), nil
}

func (b *MsgBackend) GroupInvites(groupID string) ([]GroupInviteDTO, error) {
	list, err := b.app.GroupInvites(groupID)
	if err != nil {
		return nil, Err(err)
	}
	ms, _ := b.app.GroupMembers(groupID)
	canRevoke := b.standing(groupID, ms).perms&convlog.PermManageRoles != 0
	p := b.names()
	out := make([]GroupInviteDTO, 0, len(list))
	for _, i := range list {
		out = append(out, b.inviteDTO(i, canRevoke, p))
	}
	return out, nil
}

func (b *MsgBackend) GroupInviteRevoke(groupID, nonce string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.GroupInviteRevoke(ctx, groupID, nonce))
}

// GetGroupInvite is the quick link of a group: a week, the default role, no limit. Reading it makes
// nothing while one is in place: the app finds its own quick invitation and shows it again, and a
// new one appears only when there is none or when less than a day of it is left. The terms that
// tell it apart (its maker, the default role, no limit, no approval, a day left) are checked in the
// app (app.GroupQuickLink), so no field and no event of the wire changes. The quick invitation of
// v1 (pkg/api/node/group_requests.go, quickInvite) is the same idea: one kept invitation instead of
// one per read.
func (b *MsgBackend) GetGroupInvite(groupID string) (string, error) {
	l := quickLock(groupID)
	l.Lock()
	defer l.Unlock()
	link, ok, err := b.app.GroupQuickLink(groupID)
	if err != nil {
		return "", Err(err)
	}
	if ok {
		return link, nil
	}
	ctx, cancel := Ctx()
	defer cancel()
	i, err := b.app.GroupInviteCreate(ctx, groupID, app.InviteSpec{TTL: app.QuickInviteTTL, Label: app.QuickInviteLabel})
	if err != nil {
		return "", Err(err)
	}
	return i.Link, nil
}

var (
	// quickMu guards the locks below: one lock per group, so two reads of another group never wait.
	quickMu    sync.Mutex
	quickLocks = map[string]*sync.Mutex{}
)

// quickLock is the one lock of a group's quick link: two readers cannot make two invitations.
func quickLock(group string) *sync.Mutex {
	quickMu.Lock()
	defer quickMu.Unlock()
	l := quickLocks[group]
	if l == nil {
		l = &sync.Mutex{}
		quickLocks[group] = l
	}
	return l
}

// AddGroupMember invites a contact: a personal invitation in their chat. They are a member once they
// accept it. The argument is the contact's node ID (the key of its account is taken too, as in v1).
func (b *MsgBackend) AddGroupMember(groupID, pubKeyHex string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(AsContact(pubKeyHex, func(node string) error { return b.app.GroupAddMember(ctx, groupID, node) }))
}

// GroupSnapshotExport writes a group file (.fogzip of protocol 2) sealed with the password.
func (b *MsgBackend) GroupSnapshotExport(groupID, path, password string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.GroupSnapshotExport(ctx, groupID, path, password))
}

// GroupSnapshotImport opens a group file; the file of v1 is refused with its own text.
func (b *MsgBackend) GroupSnapshotImport(path, password string) (GroupSnapshotInfo, error) {
	ctx, cancel := Ctx()
	defer cancel()
	g, n, err := b.app.GroupSnapshotImport(ctx, path, password)
	if err != nil {
		return GroupSnapshotInfo{}, Err(err)
	}
	return GroupSnapshotInfo{Group: b.groupDTO(g), Events: n}, nil
}

// AccountExport writes a copy of the account (contacts, profile, choices, ways back into spaces) sealed with the password.
func (b *MsgBackend) AccountExport(path, password string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.ExportAccount(ctx, path, password))
}

// AccountImport takes a copy of this account in; its spaces are joined in the background.
func (b *MsgBackend) AccountImport(path, password string) (AccountImportInfo, error) {
	ctx, cancel := Ctx()
	defer cancel()
	r, err := b.app.ImportAccount(ctx, path, password)
	if err != nil {
		return AccountImportInfo{}, Err(err)
	}
	return AccountImportInfo{Contacts: r.Contacts, Rules: r.Rules, Profile: r.Profile, Spaces: len(r.Spaces)}, nil
}

// AccountInvites counts the invitations that copies of the account hold in the spaces (the note "account").
func (b *MsgBackend) AccountInvites() (int, error) {
	n, err := b.app.AccountInvites()
	return n, Err(err)
}

// AccountInvitesRevoke ends all of them and tells how many it ended.
func (b *MsgBackend) AccountInvitesRevoke() (int, error) {
	ctx, cancel := Ctx()
	defer cancel()
	n, err := b.app.RevokeAccountInvites(ctx)
	return n, Err(err)
}

// AccountApplyCopy takes a copy of this account in that came in memory from the main device (a device link).
func (b *MsgBackend) AccountApplyCopy(raw []byte) (AccountImportInfo, error) {
	ctx, cancel := Ctx()
	defer cancel()
	r, err := b.app.ImportAccountPlain(ctx, raw)
	if err != nil {
		return AccountImportInfo{}, Err(err)
	}
	return AccountImportInfo{Contacts: r.Contacts, Rules: r.Rules, Profile: r.Profile, Spaces: len(r.Spaces)}, nil
}

func (b *MsgBackend) GroupInviteContacts(groupID string, peerIDs []string, role string) (int, error) {
	ctx, cancel := Ctx()
	defer cancel()
	n, err := b.app.GroupInviteContacts(ctx, groupID, peerIDs, role)
	return n, Err(err)
}

func (b *MsgBackend) InspectGroupInvite(text string) (GroupInvitePreview, error) {
	p, err := b.app.InspectGroupInvite(text)
	if err != nil {
		return GroupInvitePreview{}, Err(err)
	}
	return GroupInvitePreview{GroupID: p.GroupID, Title: p.Title, Kind: v1Kind(p.Kind), Approval: p.Approval, Exp: p.Expires, Joined: p.Member}, nil
}

func (b *MsgBackend) GroupJoinRequests(groupID string) ([]GroupJoinRequestDTO, error) {
	list, err := b.app.GroupJoinRequests(groupID)
	if err != nil {
		return nil, Err(err)
	}
	out := make([]GroupJoinRequestDTO, 0, len(list))
	for _, r := range list {
		d := GroupJoinRequestDTO{PeerID: r.Node, TS: r.TS, Invite: r.Invite, Name: r.Name}
		if len(r.Avatar) > 0 {
			d.Avatar = pictureDataURL(r.Avatar)
		}
		out = append(out, d)
	}
	return out, nil
}

func (b *MsgBackend) GroupJoinDecide(groupID, peerID string, accept bool) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.GroupJoinDecide(ctx, groupID, peerID, accept))
}

// ---- channels, categories, threads ---------------------------------------------------------------------------

func (b *MsgBackend) channelView(groupID string, ch convlog.Channel, stats map[string]app.ChannelStat) ChannelDTO {
	d := ChannelFrom(ch)
	if st, ok := stats[ch.ID]; ok {
		d.Unread, d.Mentions, d.LastTS = st.Unread, st.Mentions, st.LastTS
		if st.Last != nil {
			m := b.names().msg(*st.Last)
			d.Last = &m
		}
	}
	if ch.Voice {
		if i, ok := b.app.ActiveGroupCall(groupID, ch.ID); ok {
			c := GroupCallFrom(i)
			d.Call = &c
		}
	}
	if r, err := b.app.GroupRights(groupID, ch.ID); err == nil {
		d.CanSend = r.Send && !ch.Voice && !ch.Category
		d.CanJoin = r.Voice && ch.Voice
	}
	return d
}

func (b *MsgBackend) ChatChannels(ref ChatRef) ([]ChannelDTO, error) {
	chs, err := b.app.GroupChannels(ref.ID)
	if err != nil {
		return nil, Err(err)
	}
	stats, _ := b.app.GroupChannelStats(ref.ID) // the news are a gift: the list stands without them
	out := make([]ChannelDTO, 0, len(chs))
	for _, ch := range chs {
		out = append(out, b.channelView(ref.ID, ch, stats))
	}
	return out, nil
}

func specToApp(s ChannelSpec) convlog.ChannelSpec {
	return convlog.ChannelSpec{ID: s.ID, Name: s.Name, Topic: s.Topic, Parent: s.Parent, Open: s.Open, Voice: s.Voice, ReadOnly: s.ReadOnly, Broadcast: s.Broadcast,
		Category: s.Category, Position: s.Position, SlowSecs: s.SlowSecs, Overrides: s.Overrides}
}

func (b *MsgBackend) ChatChannelSave(ref ChatRef, spec ChannelSpec) (ChannelDTO, error) {
	ctx, cancel := Ctx()
	defer cancel()
	ch, err := b.app.GroupChannelSave(ctx, ref.ID, specToApp(spec))
	if err != nil {
		return ChannelDTO{}, Err(err)
	}
	return b.channelView(ref.ID, ch, nil), nil
}

func (b *MsgBackend) ChatChannelRemove(ref ChatRef, id string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.GroupChannelRemove(ctx, ref.ID, id))
}

func (b *MsgBackend) ChatChannelMove(ref ChatRef, id string, index int) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.GroupChannelMove(ctx, ref.ID, id, index))
}

func (b *MsgBackend) ChatChannelPlace(ref ChatRef, id, parent string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.GroupChannelPlace(ctx, ref.ID, id, parent))
}

func (b *MsgBackend) ChatCategoriesSetup(ref ChatRef, textName, voiceName string) ([]string, error) {
	ctx, cancel := Ctx()
	defer cancel()
	ids, err := b.app.GroupCategoriesSetup(ctx, ref.ID, textName, voiceName)
	if err != nil {
		return nil, Err(err)
	}
	if ids == nil {
		ids = []string{}
	}
	return ids, nil
}

func (b *MsgBackend) ChatMainChannel(ref ChatRef) (ChannelDTO, error) {
	ch, err := b.app.GroupMainChannel(ref.ID)
	if err != nil {
		return ChannelDTO{}, Err(err)
	}
	stats, _ := b.app.GroupChannelStats(ref.ID)
	d := b.channelView(ref.ID, ch, nil)
	if st, ok := stats[""]; ok { // the main channel is the chat itself
		d.Unread, d.Mentions, d.LastTS = st.Unread, st.Mentions, st.LastTS
		if st.Last != nil {
			m := b.names().msg(*st.Last)
			d.Last = &m
		}
	}
	return d, nil
}

func (b *MsgBackend) ChatMainChannelSave(ref ChatRef, spec ChannelSpec) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.GroupMainChannelSave(ctx, ref.ID, specToApp(spec)))
}

func (b *MsgBackend) ChatGroupPhoto(ref ChatRef, photoBase64 string) error {
	var photo []byte
	if photoBase64 != "" {
		var err error
		if photo, err = base64.StdEncoding.DecodeString(photoBase64); err != nil {
			return &UserError{Msg: "Не удалось прочитать картинку"}
		}
	}
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.GroupPhoto(ctx, ref.ID, photo))
}

func (b *MsgBackend) ChatThreads(ref ChatRef) ([]ChatMessage, error) {
	ctx, cancel := Ctx()
	defer cancel()
	ms, err := b.app.ChatThreads(ctx, AppRef(ref))
	if err != nil {
		return nil, Err(err)
	}
	return b.fillCan(AppRef(ref), b.names().msgs(ms)), nil
}

func (b *MsgBackend) ChatThreadTitle(ref ChatRef, root, title string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.ChatThreadTitle(ctx, AppRef(ref), root, title))
}

// ---- the group chat of v1 ----------------------------------------------------------------------------------------

func (b *MsgBackend) groupMsg(p *peerNames, groupID string, m convlog.Message) GroupMessageDTO {
	d := GroupMessageDTO{ID: m.ID, GroupID: groupID, Sender: p.of(m.Author), Text: m.Text, Timestamp: m.TS, IsMine: m.Mine, Verified: true}
	if m.File != nil {
		d.File = &GroupFileDTO{ID: m.File.ID, Name: m.File.Name, Size: m.File.Size, Mime: m.File.Mime, Thumb: ThumbOK(m.File.Thumb),
			TW: m.File.W, TH: m.File.H, Channel: m.Channel, Thread: m.Thread}
	}
	return d
}

func (b *MsgBackend) GetGroupMessages(groupID string, limit int) ([]GroupMessageDTO, error) {
	ctx, cancel := Ctx()
	defer cancel()
	page, err := b.app.ChatHistory(ctx, app.ChatRef{Kind: app.KindGroup, ID: groupID}, "", limit)
	if err != nil {
		return nil, Err(err)
	}
	p := b.names()
	out := make([]GroupMessageDTO, 0, len(page.Messages))
	for _, m := range page.Messages {
		out = append(out, b.groupMsg(p, groupID, m))
	}
	return out, nil
}

func (b *MsgBackend) SendGroupMessage(groupID, text string) (GroupMessageDTO, error) {
	ctx, cancel := Ctx()
	defer cancel()
	m, err := b.app.ChatSend(ctx, app.ChatRef{Kind: app.KindGroup, ID: groupID}, app.SendReq{Text: text})
	if err != nil && m.ID == "" {
		return GroupMessageDTO{}, Err(err)
	}
	return b.groupMsg(b.names(), groupID, m), Err(err)
}

// SubscribeGroupEvents tells the events of the groups: a message of another member, and a change of the
// membership (the chat was computed again). Calls and the rest of the v1 kinds are the call layer's.
// groupEventHandler is what the screen is told of the events of the groups: the kinds it knows, in the screen's forms.
func (b *MsgBackend) groupEventHandler(cb func(GroupEvent)) func(app.GroupEvent) {
	return func(ev app.GroupEvent) {
		switch ev.Kind {
		case "requests", "added", "removed", "history", "call", "callactive", "callend", "callthrow", "callcfg", "callscrawl", "calldanmaku", "calldice", "pixel", "calldoor", "callclip", "callsnap", "callother", "callmove", "avatar", "look":
		case "callstage", "callhand", "callyou":
			if StageEventKind(ev.Kind) {
				cb(StageGroupEvent(ev))
			}
			return
		default:
			return
		}
		title := ev.Title
		if title == "" {
			if g, err := b.app.GroupInfoOf(ev.Group); err == nil {
				title = g.Title
			}
		}
		cb(GroupEvent{Kind: ev.Kind, GroupID: ev.Group, Title: title, From: ev.From, Reason: ev.Reason, CallID: ev.CallID, Coordinator: ev.Coordinator, Room: ev.Room, Count: ev.Count,
			Throw: ev.Throw, Target: ev.Target, Throws: ev.Throws, Switches: ev.Switches, Scrawl: ScrawlFrom(ev.Scrawl), Danmaku: DanmakuFrom(ev.Danmaku), Dice: DiceFrom(ev.Dice), Phase: ev.Phase, ClipStream: ClipStream(ev.Clip), ClipSeconds: ClipSeconds(ev.Clip), SnapTiles: SnapTiles(ev.Snap)})
	}
}

func (b *MsgBackend) SubscribeGroupEvents(cb func(GroupEvent)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cancelGroup != nil {
		b.cancelGroup()
		b.cancelGroup = nil
	}
	if cb == nil {
		return
	}
	cancelEv := b.app.SubscribeGroupEvents(b.groupEventHandler(cb))
	cancelChats := b.app.SubscribeChats(func(c app.ConvChange) {
		if c.Ref.Kind != app.KindGroup {
			return
		}
		title := ""
		if g, err := b.app.GroupInfoOf(c.Ref.ID); err == nil {
			title = g.Title
		}
		if c.Reload {
			cb(GroupEvent{Kind: "members", GroupID: c.Ref.ID, Title: title})
		}
		p := b.names()
		// only a message that is new tells the user; an edit or a reaction reaches the screen as conv:change
		fresh := make(map[string]bool, len(c.Fresh))
		for _, id := range c.Fresh {
			fresh[id] = true
		}
		for _, m := range c.Messages {
			if !m.Mine && !m.Silent && fresh[m.ID] {
				cb(GroupEvent{Kind: "message", GroupID: c.Ref.ID, Title: title, From: p.of(m.Author), MessageID: m.ID})
			}
		}
	})
	b.cancelGroup = func() { cancelEv(); cancelChats() }
}

// pictureDataURL is a member's picture as a data URL: a JPEG or a WebP (member-profile.md §2).
func pictureDataURL(p []byte) string {
	mime := "image/jpeg"
	if len(p) >= 12 && string(p[:4]) == "RIFF" && string(p[8:12]) == "WEBP" {
		mime = "image/webp"
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(p)
}

// ForgetGroup removes a space this node is not in (ended by a removal or a ban, or a request it gave up) from the list.
func (b *MsgBackend) ForgetGroup(groupID string) error {
	return Err(b.app.ForgetGroup(groupID))
}
