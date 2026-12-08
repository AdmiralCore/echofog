package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sort"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/services/groups"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// ---- members -------------------------------------------------------------------------------------------------

func (a *App) memberOf(cv Convs, c convlog.Conv, node string) (convlog.GroupMember, error) {
	for _, m := range cv.Log().Members(c) {
		if m.Pub != ([32]byte{}) && nodeHexOfPub(m.Pub) == node {
			return m, nil
		}
	}
	return convlog.GroupMember{}, ErrNoMember
}

// GroupMembers lists a group's members, the owner first.
func (a *App) GroupMembers(id string) ([]GroupMember, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return nil, err
	}
	self := cv.Log().Self()
	var out []GroupMember
	for _, m := range cv.Log().Members(c) {
		gm := GroupMember{Role: m.Role.Name, Title: m.Role.Title, Rank: m.Role.Rank, Owner: m.Role.Rank >= 100, Self: m.Peer == self,
			Timeout: cv.Log().TimeoutOf(c, m.Peer)}
		gm.Forked = gm.Owner && cv.Log().ChainForked(c, m.Peer)
		if gm.Title == "" {
			gm.Title = m.Role.Name
		}
		if m.Pub == ([32]byte{}) {
			gm.Node = hex.EncodeToString(m.Peer[:])
		} else {
			gm.Node = nodeHexOfPub(m.Pub)
			a.cmu.Lock()
			rec, lerr := a.loadContact(gm.Node)
			a.cmu.Unlock()
			if lerr == nil {
				gm.Alias = rec.Alias
			}
			if p, ok := cv.Log().MemberProfile(c, m.Peer); ok {
				gm.Name, gm.Avatar = p.Name, p.Avatar
				gm.CanAddContact = p.Permit != nil && permitLive(p.Permit, a.cfg.Clock.Now()) && m.Peer != self
			}
			if n, ok := nodeBytes(gm.Node); ok {
				// only a contact has told it: the profile in the space carries no such flag
				gm.HidesPresence = a.ContactHidesPresence(gm.Node)
				gm.Online = !gm.HidesPresence && a.Connected(types.PeerID(n))
			}
		}
		out = append(out, gm)
	}
	return out, nil
}

// GroupSetRole gives a member a role.
func (a *App) GroupSetRole(ctx context.Context, id, node, role string) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	m, err := a.memberOf(cv, c, node)
	if err != nil {
		return err
	}
	raw, err := a.memberEvent(cv, c, &convlog.MemberBody{Action: convlog.MemberRole, Member: m.Pub[:], Role: role})
	if err != nil {
		return err
	}
	a.publishGroup(ctx, cv, c, raw)
	return nil
}

// GroupTransfer would hand the group over to a member. It is put off: without witnesses two
// hand-overs signed on two branches cannot be told apart (services.md §10).
func (a *App) GroupTransfer(context.Context, string, string) error { return ErrNotSupported }

// GroupRemove removes a member, or bans them.
func (a *App) GroupRemove(ctx context.Context, id, node string, ban bool) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	m, err := a.memberOf(cv, c, node)
	if err != nil {
		return err
	}
	if m.Peer == cv.Log().Self() {
		return a.LeaveGroup(ctx, id)
	}
	act := convlog.MemberRemove
	if ban {
		act = convlog.MemberBan
	}
	raw, err := a.memberEvent(cv, c, &convlog.MemberBody{Action: act, Member: m.Pub[:]})
	if err != nil {
		return err
	}
	a.publishGroup(ctx, cv, c, raw)
	// the member list no longer holds them: they hear of it from us
	a.forgetHanded(id, m.Pub) // the one removed may be given the history again when they come back by a link
	a.sendEvent(ctx, m.Pub, raw)
	return nil
}

// sendEvent hands one log event to one account.
func (a *App) sendEvent(ctx context.Context, pub [32]byte, raw []byte) {
	if a.cfg.Chat == nil {
		return
	}
	node, pm := convsync.NodeOf(pub), &chatpb.PersonalMessageProto{ConvEvent: raw}
	if _, err := a.cfg.Chat.Send(ctx, node, pm); err != nil {
		convsync.LogUnsent(node, pm, err)
	}
}

// GroupTimeout keeps a member from writing for the minutes (0 lifts a timeout).
func (a *App) GroupTimeout(ctx context.Context, id, node string, minutes int) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	if minutes < 0 || minutes > maxTimeoutMinutes {
		return ErrRequest
	}
	m, err := a.memberOf(cv, c, node)
	if err != nil {
		return err
	}
	until := a.cfg.Clock.Now().Add(time.Duration(minutes) * time.Minute).Unix()
	if minutes == 0 {
		until = 1 // a time long past lifts it
	}
	raw, _, err := cv.Log().AppendTimeout(c, m.Pub[:], until, cv.Log().AuthorSeq(c, m.Peer))
	if err != nil {
		return rightErr(err)
	}
	a.publishGroup(ctx, cv, c, raw)
	return nil
}

// ---- roles ---------------------------------------------------------------------------------------------------

var builtinRoles = []string{"owner", "admin", "moderator", "member", "subscriber", "restricted"}

// GroupRoles lists the roles of a group: the built-in ones as the log changed them, and the custom ones.
func (a *App) GroupRoles(id string) ([]GroupRole, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return nil, err
	}
	byID := map[string]GroupRole{}
	for _, n := range builtinRoles {
		r, _ := groups.ResolveRole(n)
		byID[n] = GroupRole{ID: n, Title: n, Rank: r.Rank, Perms: uint32(r.Permissions), Builtin: true}
	}
	for _, r := range cv.Log().Roles(c) {
		_, builtin := byID[r.Name]
		t := r.Title
		if t == "" {
			t = r.Name
		}
		byID[r.Name] = GroupRole{ID: r.Name, Title: t, Color: r.Color, Rank: r.Rank, Perms: r.Perms, Builtin: builtin}
	}
	out := make([]GroupRole, 0, len(byID))
	for _, r := range byID {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Rank != out[j].Rank {
			return out[i].Rank > out[j].Rank
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// GroupRoleSave makes or changes a role.
func (a *App) GroupRoleSave(ctx context.Context, id string, r GroupRole) (GroupRole, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return GroupRole{}, err
	}
	if r.ID == "" { // a new role: the core mints its id, as the protocol-1 backend does
		b := make([]byte, 4)
		if _, err := rand.Read(b); err != nil {
			return GroupRole{}, err
		}
		r.ID = "r-" + hex.EncodeToString(b)
	}
	raw, _, err := cv.Log().AppendRole(c, &convlog.RoleDef{Id: r.ID, Title: r.Title, Color: r.Color, Rank: int32(r.Rank), Perms: r.Perms})
	if err != nil {
		if errors.Is(err, convlog.ErrBadBody) {
			return GroupRole{}, ErrRoleRequest
		}
		return GroupRole{}, rightErr(err)
	}
	a.publishGroup(ctx, cv, c, raw)
	roles, _ := a.GroupRoles(id)
	for _, x := range roles {
		if x.ID == r.ID {
			return x, nil
		}
	}
	return r, nil
}

// GroupRoleRemove removes a custom role; its members get the group's default role.
func (a *App) GroupRoleRemove(ctx context.Context, id, role string) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	raw, _, err := cv.Log().AppendRole(c, &convlog.RoleDef{Id: role, Removed: true})
	if err != nil {
		if errors.Is(err, convlog.ErrBadBody) {
			return ErrRequest
		}
		return rightErr(err)
	}
	a.publishGroup(ctx, cv, c, raw)
	return nil
}

// GroupRights is what this node's account may do in a channel ("" the main one).
func (a *App) GroupRights(id, channel string) (convlog.Rights, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return convlog.Rights{}, err
	}
	l := cv.Log()
	r := l.RightsIn(c, l.Self(), channel)
	if l.Closed(c) {
		return convlog.Rights{Member: r.Member}, nil // an archive: read, nothing else
	}
	// a read-only channel and a slow mode narrow what the role allows
	r.Send = r.Send && l.MayPost(c, l.Self(), channel, false, false)
	return r, nil
}

// GroupModerationLog is the moderation log of a group, the newest first.
func (a *App) GroupModerationLog(id string) ([]convlog.ModEntry, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return nil, err
	}
	return cv.Log().ModLog(c, 500), nil
}

// ErrAlreadyMember reports an invitation to somebody who is in the group.
var ErrAlreadyMember = errors.New("app: already in the group")

// GroupAddMember invites a contact to a group: a personal invitation in their chat, made with the
// existing invitation (one use, a week). They are a member only once they accept it (JoinGroup); until
// then nothing changes in the group.
func (a *App) GroupAddMember(ctx context.Context, id, node string) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	nb, ok := nodeBytes(node)
	if !ok {
		return ErrNoContact
	}
	a.cmu.Lock()
	rec, lerr := a.loadContact(node)
	a.cmu.Unlock()
	switch {
	case lerr != nil:
		return ErrNoContact
	case rec.Blocked:
		return ErrBlocked
	}
	if a.cfg.PubOf != nil {
		if pub, perr := a.cfg.PubOf(ctx, nb); perr == nil && convsync.NodeOf(pub) == nb && cv.Log().Participant(c, types.PeerPubKeyToID(pub)) {
			return ErrAlreadyMember
		}
	}
	inv, err := a.GroupInviteCreate(ctx, id, InviteSpec{TTL: 7 * 24 * time.Hour, Uses: 1})
	if err != nil {
		return err
	}
	// a message that is kept but not yet delivered is sent: the sync or a mailbox takes it on
	if m, err := a.ChatSend(ctx, ChatRef{Kind: KindDM, ID: node}, SendReq{Text: inv.Link}); err != nil && m.ID == "" {
		return err
	}
	return nil
}
