package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/services/groups"
)

// ---- invitations ---------------------------------------------------------------------------------------------

func inviteInfo(i convlog.Invite) GroupInvite {
	return GroupInvite{Nonce: i.N, Role: i.Role, Label: i.Label, Issuer: hex.EncodeToString(i.Issuer[:]), Exp: i.Exp, Uses: i.Uses,
		Used: i.Used, Revoked: i.Revoked, Approval: i.Approval}
}

// GroupInviteCreate makes an invitation and its link. One maker keeps twenty active invitations in
// a group at most: past it the request is refused here, which is the one place every panel, contact
// invitation and quick link goes through. The link is made first, with the way to this node when it
// has no listener, and the invitation is written only then: a failure leaves nothing behind.
func (a *App) GroupInviteCreate(ctx context.Context, id string, s InviteSpec) (GroupInvite, error) {
	b, cv, c, r, err := a.grp(id)
	if err != nil {
		return GroupInvite{}, err
	}
	if s.TTL < inviteMin || s.TTL > inviteMax {
		return GroupInvite{}, ErrRequest
	}
	if s.Approval {
		if r.Genesis.Type != groups.GroupTypePrivateGroup {
			// the log lets anybody join an open group or a channel by themselves: no border there
			return GroupInvite{}, ErrRequest
		}
		if !cv.Log().RightsOf(c, cv.Log().Self()).Roles {
			// only who may let in keeps the requests: made by anybody else, they would be lost
			return GroupInvite{}, ErrNoRight
		}
	}
	nonce, err := newNonce(rand.Read)
	if err != nil {
		return GroupInvite{}, err
	}
	now := a.cfg.Clock.Now()
	a.invites.mu.Lock()
	full := activeInvites(cv, c, now.Unix()) >= MaxActiveInvites
	a.invites.mu.Unlock()
	if full {
		return GroupInvite{}, ErrTooManyInvites // asked before a way is made for nothing
	}
	exp := now.Add(s.TTL).Unix()
	var way *inviteWay
	if !s.noWay {
		// it waits for the entry node: not under invites.mu
		if way, err = a.newInviteWay(ctx, s.Uses, exp); err != nil {
			return GroupInvite{}, err
		}
	}
	link, err := b.signInvite(r.Genesis, nonce, exp, s.Approval, way, a.admitQueues(cv, c, r))
	if err != nil {
		a.endWay(ctx, way)
		return GroupInvite{}, err
	}
	raw, made, err := a.writeInvite(cv, c, id, way, &convlog.InviteDef{N: nonce, Exp: exp, Uses: s.Uses, Role: s.Role,
		Label: s.Label, Approval: s.Approval}, now.Unix())
	if err != nil {
		a.endWay(ctx, way)
		return GroupInvite{}, err
	}
	if made > inviteWarnPerMinute {
		slog.Warn("group: invitations are made too often; a panel may be asking for one on every event",
			"group", id, "in_a_minute", made)
	}
	a.publishGroup(ctx, cv, c, raw)
	inv, _ := cv.Log().InviteOf(c, nonce)
	out := inviteInfo(inv)
	out.Link, out.Web = link, a.webInvite(link)
	return out, nil
}

// writeInvite puts an invitation into the log and keeps the way of its link, in one step with the
// count of the active ones. It tells how many invitations were made in the last minute.
func (a *App) writeInvite(cv Convs, c convlog.Conv, id string, way *inviteWay, def *convlog.InviteDef, now int64) ([]byte, int, error) {
	a.invites.mu.Lock()
	defer a.invites.mu.Unlock()
	if activeInvites(cv, c, now) >= MaxActiveInvites {
		return nil, 0, ErrTooManyInvites
	}
	if err := a.keepInviteWay(id, def.N, way); err != nil {
		return nil, 0, err
	}
	raw, _, err := cv.Log().AppendInvite(c, def)
	if err != nil {
		if way != nil {
			_ = a.cfg.Store.Delete(a.linkCardKey(id, def.N))
		}
		if errors.Is(err, convlog.ErrBadBody) {
			return nil, 0, ErrRequest
		}
		return nil, 0, rightErr(err)
	}
	return raw, a.invites.countLocked(id, now), nil
}

// GroupInvites lists the invitations of a group, the newest first.
func (a *App) GroupInvites(id string) ([]GroupInvite, error) {
	b, cv, c, r, err := a.grp(id)
	if err != nil {
		return nil, err
	}
	self := cv.Log().Self()
	var out []GroupInvite
	for _, i := range cv.Log().Invites(c) {
		gi := inviteInfo(i)
		if i.Issuer == self && !i.Spent() {
			gi.Link, _ = b.signInvite(r.Genesis, i.N, i.Exp, i.Approval, a.inviteWayOf(id, i.N), a.admitQueues(cv, c, r))
			gi.Web = a.webInvite(gi.Link)
		}
		out = append(out, gi)
	}
	return out, nil
}

// GroupQuickLink shows the quick link of a group: the invitation this node made with the note
// "quick", the default role, no limit, no approval and a day or more left. It makes nothing. An
// invitation of somebody else, or one made with other terms, is not this link.
func (a *App) GroupQuickLink(id string) (string, bool, error) {
	b, cv, c, r, err := a.grp(id)
	if err != nil {
		return "", false, err
	}
	self := cv.Log().Self()
	now := a.cfg.Clock.Now().Unix()
	for _, i := range cv.Log().Invites(c) {
		if i.Label != QuickInviteLabel || i.Issuer != self || i.Spent() || i.Role != "" || i.Uses != 0 || i.Approval {
			continue
		}
		if i.Exp-now < int64(QuickInviteRenew/time.Second) {
			continue
		}
		way := a.inviteWayOf(id, i.N)
		if way == nil && a.reachOnly() {
			continue // made on a node that could not carry its way: a new one is made
		}
		link, err := b.signInvite(r.Genesis, i.N, i.Exp, i.Approval, way, a.admitQueues(cv, c, r))
		if err != nil {
			return "", false, err
		}
		return link, true, nil
	}
	return "", false, nil
}

// GroupInviteRevoke ends an invitation.
func (a *App) GroupInviteRevoke(ctx context.Context, id, nonce string) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	inv, ok := cv.Log().InviteOf(c, nonce)
	if !ok {
		return ErrRequest
	}
	raw, _, err := cv.Log().AppendInvite(c, &convlog.InviteDef{N: nonce, Exp: inv.Exp, Revoked: true})
	if err != nil {
		return rightErr(err)
	}
	a.publishGroup(ctx, cv, c, raw)
	a.dropInviteWay(ctx, id, nonce)
	return nil
}

// GroupInviteContacts sends the contacts an invitation to the group, as a message in their chat. It
// returns how many were sent.
func (a *App) GroupInviteContacts(ctx context.Context, id string, nodes []string, role string) (int, error) {
	if _, _, _, _, err := a.grp(id); err != nil {
		return 0, err
	}
	var targets []string
	seen := map[string]bool{}
	for _, n := range nodes {
		if seen[n] {
			continue
		}
		seen[n] = true
		a.cmu.Lock()
		rec, err := a.loadContact(n)
		a.cmu.Unlock()
		if err == nil && !rec.Blocked {
			targets = append(targets, n)
		}
	}
	if len(targets) == 0 {
		return 0, nil
	}
	inv, err := a.GroupInviteCreate(ctx, id, InviteSpec{TTL: 7 * 24 * time.Hour, Uses: uint32(len(targets)), Role: role})
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, n := range targets {
		if _, err := a.ChatSend(ctx, ChatRef{Kind: KindDM, ID: n}, SendReq{Text: inv.Link}); err == nil {
			sent++
		}
	}
	return sent, nil
}

// InspectGroupInvite shows what a link leads to. A link that is bad, forged or past its term is
// refused with the one ErrInvite; what the group's members decided later (a revocation, a ban) is
// not known here and not shown.
func (a *App) InspectGroupInvite(link string) (InvitePreview, error) {
	b, cv, err := a.groupEnv()
	if err != nil {
		return InvitePreview{}, err
	}
	p, err := b.parseInvite(link)
	if err != nil {
		return InvitePreview{}, err
	}
	if p.Exp <= a.cfg.Clock.Now().Unix() {
		return InvitePreview{}, ErrInviteExpired
	}
	g := p.Genesis
	out := InvitePreview{GroupID: g.GroupID, Title: g.Title, Description: g.Description, Kind: groupKind(g.Type), Expires: p.Exp, Approval: p.Approval}
	if r, ok := b.rec(g.GroupID); ok {
		c := convlog.Group(g.GroupID)
		if out.Member = cv.Log().Participant(c, cv.Log().Self()); out.Member {
			out.Title, out.Description = groupAbout(cv, c, r) // the link carries the name the group was born with
		}
	}
	return out, nil
}

// inviteBook is what an App remembers of the invitations it makes.
type inviteBook struct {
	// mu makes the count of the active invitations and the event that raises it one step, so two
	// makers (or a panel stuck in a loop) cannot slip past the ceiling.
	mu sync.Mutex
	// times is when the invitations of a group were made here: the last minute only.
	times map[string][]int64
}

// activeInvites counts the invitations this node made in the group that still let people in: not
// revoked, not used up, not over.
func activeInvites(cv Convs, c convlog.Conv, now int64) int {
	self := cv.Log().Self()
	n := 0
	for _, i := range cv.Log().Invites(c) {
		if i.Issuer == self && !i.Spent() && i.Exp > now {
			n++
		}
	}
	return n
}

// countLocked notes an invitation just made and tells how many were made in the last minute.
// mu is held.
func (b *inviteBook) countLocked(group string, now int64) int {
	ts := b.times[group]
	old := 0
	for old < len(ts) && ts[old] < now-60 {
		old++
	}
	ts = append(ts[old:], now)
	if len(ts) > 64 { // the warning already fired: the slice must not grow without end
		ts = ts[len(ts)-64:]
	}
	if b.times == nil {
		b.times = map[string][]int64{}
	}
	b.times[group] = ts
	return len(ts)
}
