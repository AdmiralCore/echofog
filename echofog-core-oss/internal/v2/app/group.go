package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/services/groups"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/pkg/api/types"
	"google.golang.org/protobuf/proto"
)

// ErrStillIn reports a local removal of a group this node is still a member of with others.
var ErrStillIn = errors.New("app: leave the group first")

// ErrTooManyInvites reports one invitation more than a maker may keep active in a group.
var ErrTooManyInvites = errors.New("app: too many active invitations")

// ErrChannelRequest reports a channel or a category whose parameters are not usable (a name that is
// too long, a topic, a slow mode, a category that is a room). It is separate from ErrRequest so the
// window says what is wrong with the channel instead of talking about the term and the entries of
// an invitation.
var ErrChannelRequest = errors.New("app: bad channel")

// ErrPendingAdmission reports the chat of a group this node asked to join and has not been let into.
var ErrPendingAdmission = errors.New("app: waiting to be let in")

// ErrAdmissionExpired reports the chat of a group whose wait for an admission is over: the request is
// not repeated any more.
var ErrAdmissionExpired = errors.New("app: nobody answered in time")

const (
	// joinRetry is the time between two repeats of a join message while a group waits for an answer.
	joinRetry = 30 * time.Minute
	// handOversPerMinute and handOverBurst bound the histories of one group handed over on the word of a join message. Such a
	// message costs its sender a couple of kilobytes and a key made for nothing, and is answered with up to handOverBytes, an
	// event a letter. The burst lets a link shared with a crowd bring in thirty at once; what comes after waits for the rate, so
	// that a flood costs the node no more than handOversPerMinute for as long as it lasts, and one burst after a quiet.
	handOversPerMinute = 10
	handOverBurst      = 30
	// handOverCost is the time that earns one hand-over.
	handOverCost = time.Minute / handOversPerMinute
	// historyFor is the longest the history read for one newcomer serves the next ones.
	historyFor = 10 * time.Second
)

const (
	// inviteMin and inviteMax bound the term of an invitation.
	inviteMin = time.Minute
	inviteMax = 365 * 24 * time.Hour
	// maxTimeoutMinutes is the longest timeout the log takes (28 days).
	maxTimeoutMinutes = 28 * 24 * 60
	// maxJoinRequests bounds the requests kept for one group, maxRequestsPerInvite those of one
	// invitation in it: one link in many hands does not fill the group's list.
	maxJoinRequests      = 200
	maxRequestsPerInvite = 20
	// handOverBytes bounds the history sent to a newcomer at once; the sync brings the rest.
	handOverBytes = 1 << 20
	// handOverEvery is the least time between two hand-overs of a group's history to one key.
	handOverEvery = 10 * time.Minute
	maxHanded     = 4096
	// requestTTL is how long a join request waits for a decision, the longest a newcomer's message is
	// repeated, and how long a wait that is over stays in the list.
	requestTTL = 7 * 24 * time.Hour
	joinPrefix = "fogjoin2:"
	// refusePrefix starts the refusal of an admission (group-invite.md section 2): sent to a newcomer whose
	// join message is right in everything but that its key is banned.
	refusePrefix = "fogjoinno2:"
	// In refuseEvery one key gets at most refuseMost refusals for one group, refuseGap apart: a person who
	// tries again is answered, a flood of join messages is not. A newcomer remembers a refusal as long.
	refuseEvery   = 10 * time.Minute
	refuseGap     = 10 * time.Second
	refuseMost    = 5
	maxJoinMsg    = 2 << 10
	requestPrefix = "jr/"
	// declinedPrefix keeps the declined requests: the newcomer, told nothing, repeats the message
	declinedPrefix = "jd/"
	// MaxActiveInvites bounds the invitations of one maker in a group that still let people in.
	MaxActiveInvites = 20
	// QuickInviteLabel marks the invitation shown as the quick link of a group.
	QuickInviteLabel = "quick"
	// QuickInviteTTL is how long the quick link lets people in: the week of v1.
	QuickInviteTTL = 7 * 24 * time.Hour
	// QuickInviteRenew: with less than this left, the quick link gives way to the next one.
	QuickInviteRenew = 24 * time.Hour
	// inviteWarnPerMinute: more invitations than this in a minute is the sign of a panel asking
	// for one on every event, not of a person sharing a group.
	inviteWarnPerMinute = 5
)

var (
	// inviteMu makes the count of the active invitations and the event that raises it one step, so
	// two makers (or a panel stuck in a loop) cannot slip past the ceiling.
	inviteMu sync.Mutex
	// inviteTimes remembers when the invitations of a group were made here: the last minute only.
	inviteTimes = map[string][]int64{}
)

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

// countInviteLocked notes an invitation just made and tells how many were made in the last minute.
// inviteMu is held.
func countInviteLocked(group string, now int64) int {
	ts := inviteTimes[group]
	old := 0
	for old < len(ts) && ts[old] < now-60 {
		old++
	}
	ts = append(ts[old:], now)
	if len(ts) > 64 { // the warning already fired: the slice must not grow without end
		ts = ts[len(ts)-64:]
	}
	inviteTimes[group] = ts
	return len(ts)
}

// GroupInfo is one line of the group list.
type GroupInfo struct {
	ID, Title, Description, Kind string
	Role                         string
	Owner                        bool
	Members                      int
	Created                      int64
	Closed                       bool // the owner closed it: an archive to read
	Pending                      bool // asked to join, waiting for a decision or for the group's history
	// PendingUntil is the time (unix seconds) up to which a newcomer's request is repeated; 0 when the
	// group does not wait for an admission.
	PendingUntil int64
	// PendingExpired: PendingUntil has passed; the request is not repeated any more.
	PendingExpired bool
	// PendingNobody: none of the join messages has reached anybody: no member who may let us in is there.
	PendingNobody bool
	// Ended: this node was removed from the group ("removed"), banned from it ("banned") or its entry was
	// refused by the one who was asked ("refused"); it stays in the list until it is removed from there.
	Ended  string
	Unread int
}

// GroupMember is one member of a group.
type GroupMember struct {
	// Forked: set on the owner who was seen signing two events after one (the window warns of it).
	Forked            bool
	Node, Role, Title string
	// Name and Avatar are the member's own profile in this space (member-profile.md); CanAddContact: the member allowed it.
	Name          string
	CanAddContact bool
	Avatar        []byte
	Rank          int
	Owner, Self   bool
	Alias         string
	Online        bool
	HidesPresence bool  // a contact asks not to be shown as online
	Timeout       int64 // unix seconds; 0: none
}

// GroupRole is a role of a group.
type GroupRole struct {
	ID, Title string
	Color     uint32
	Rank      int
	Perms     uint32
	Builtin   bool
}

// InviteSpec is an invitation as its maker wants it.
type InviteSpec struct {
	TTL         time.Duration
	Uses        uint32 // 0: no limit
	Role, Label string
	Approval    bool
	// noWay makes the invitation of a group file, whose link carries no way to anybody.
	noWay bool
}

// GroupInvite is an invitation of a group.
type GroupInvite struct {
	Nonce, Role, Label, Issuer string
	Exp                        int64
	Uses, Used                 uint32
	Revoked, Approval          bool
	Link                       string // only for one made on this node
	Web                        string // its https form, when the node has a join page
}

// InvitePreview is what a link shows before joining.
type InvitePreview struct {
	GroupID, Title, Description, Kind string
	Expires                           int64
	Approval                          bool
	Member                            bool // already in
}

// JoinRequest is a newcomer waiting for a decision.
type JoinRequest struct {
	Node   string
	TS     int64
	Invite string
	// Name and Avatar: the newcomer's profile in a space both are in; empty when there is none
	Name   string
	Avatar []byte
}

// ---- plumbing ------------------------------------------------------------------------------------------------

func (a *App) groupEnv() (*GroupBook, Convs, error) {
	if a.cfg.Groups == nil {
		return nil, nil, ErrGroupOff
	}
	cv, err := a.convs()
	if err != nil {
		return nil, nil, err
	}
	return a.cfg.Groups, cv, nil
}

// grp finds a group this node keeps.
func (a *App) grp(id string) (*GroupBook, Convs, convlog.Conv, groupRec, error) {
	b, cv, err := a.groupEnv()
	if err != nil {
		return nil, nil, convlog.Conv{}, groupRec{}, err
	}
	r, ok := b.rec(id)
	if !ok {
		return nil, nil, convlog.Conv{}, groupRec{}, ErrNoGroup
	}
	c := convlog.Group(id)
	if err := cv.Log().Open(c); err != nil {
		return nil, nil, convlog.Conv{}, groupRec{}, err
	}
	return b, cv, c, r, nil
}

// rightErr turns the log's refusal into the app's.
func rightErr(err error) error {
	if errors.Is(err, convlog.ErrClosed) {
		return ErrGroupClosed
	}
	var te *convlog.TimeoutError
	if errors.As(err, &te) {
		return fmt.Errorf("%w: %w", ErrNoRight, te)
	}
	if errors.Is(err, convlog.ErrForbidden) || errors.Is(err, convlog.ErrNotParticipant) {
		return ErrNoRight
	}
	return err
}

func (a *App) selfPubBytes() []byte { p := a.cfg.Groups.cfg.Pub; return p[:] }

// publishGroup sends an event of ours to the group. An unreachable member is not a failure of the author:
// the event is in the log and the sync brings it.
func (a *App) publishGroup(ctx context.Context, cv Convs, c convlog.Conv, raw []byte) {
	a.reachFirst(ctx, c, raw)
	_ = cv.Publish(ctx, c, raw)
}

func (a *App) memberEvent(cv Convs, c convlog.Conv, b *convlog.MemberBody) ([]byte, error) {
	body, err := proto.Marshal(b)
	if err != nil {
		return nil, err
	}
	raw, _, err := cv.Log().Append(c, convlog.Draft{Kind: convlog.KindMember, Body: body})
	return raw, rightErr(err)
}

func groupKind(t groups.GroupType) string {
	switch t {
	case groups.GroupTypePublicChannel:
		return GroupChannel
	case groups.GroupTypeOpenSwarm:
		return GroupOpen
	}
	return GroupPrivate
}

// info builds a group's line.
func (a *App) info(cv Convs, c convlog.Conv, r groupRec) GroupInfo {
	g := r.Genesis
	out := GroupInfo{ID: g.GroupID, Title: g.Title, Description: g.Description, Kind: groupKind(g.Type), Created: g.CreatedAt, Pending: true,
		Closed: cv.Log().Closed(c)}
	self := cv.Log().Self()
	members := cv.Log().Members(c)
	for _, m := range members {
		if m.Peer == self {
			out.Pending = false
			out.Role = m.Role.Name
			out.Owner = m.Role.Rank >= 100
		}
	}
	if out.Pending && r.Ended != "" && r.Ended != "banned" && (r.Ended != "refused" || !bannedHere(cv, c)) { // a ban held here is the more exact word than a refusal
		// we were removed from it: that is not a request waiting to be let in
		out.Pending, out.Ended = false, r.Ended
	}
	if out.Pending && bannedHere(cv, c) {
		// our own log holds a ban: the line says so, also while the maker, who may have lifted it, is asked
		out.Pending, out.Ended = false, "banned"
	}
	if out.Pending && a.refusedLately(g.GroupID, r.Via) {
		// refused a short while ago: the line says so while the maker is asked again, who may let us in
		out.Pending, out.Ended = false, "refused"
	}
	if !out.Pending {
		out.Members = len(members)
		if meta, ok := cv.Log().Meta(c); ok {
			out.Unread = meta.UnreadAll()
		}
	} else {
		out.PendingUntil, out.PendingExpired = r.pendingUntil(), r.waitOver(a.cfg.Clock.Now())
		out.PendingNobody = a.nobodyThere(r)
	}
	out.Title, out.Description = groupAbout(cv, c, r)
	return out
}

// ---- groups --------------------------------------------------------------------------------------------------

// CreateGroup makes a group; the caller is its owner. kind is GroupPrivate, GroupChannel or GroupOpen.
func (a *App) CreateGroup(ctx context.Context, title, desc, kind string) (GroupInfo, error) {
	b, cv, err := a.groupEnv()
	if err != nil {
		return GroupInfo{}, err
	}
	var typ groups.GroupType
	switch kind {
	case GroupPrivate:
		typ = groups.GroupTypePrivateGroup
	case GroupChannel:
		typ = groups.GroupTypePublicChannel
	case GroupOpen:
		typ = groups.GroupTypeOpenSwarm
	default:
		return GroupInfo{}, ErrBadGroup
	}
	// one rule for a name and a description, made or changed (group-meta.md §2): what could not be
	// written again by a rename is not taken here either
	title = strings.TrimSpace(title)
	desc = strings.ReplaceAll(desc, "\r\n", "\n")
	if !convlog.ValidGroupMeta(title, desc) {
		return GroupInfo{}, ErrBadGroup
	}
	pub := b.cfg.Pub
	creator := types.PeerPubKeyToID(pub)
	var salt [16]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return GroupInfo{}, err
	}
	// the history starts with this roster; the group's id names it, so no other start fits the id
	created := a.cfg.Clock.Now().UnixMilli()
	body, err := proto.MarshalOptions{Deterministic: true}.Marshal(&convlog.MemberBody{Action: convlog.MemberRoster,
		Roster: []*convlog.RosterEntry{{Member: pub[:], Role: groups.RoleOwner.Name}}})
	if err != nil {
		return GroupInfo{}, err
	}
	start := convlog.StartCommit(pub[:], 1, 1, created, body)
	gen := &groups.GroupGenesisManifest{
		GroupID: groups.StartedID(types.IdentityPublicKey(pub), salt, start),
		Title:   title, Description: desc, Type: typ, Creator: creator, CreatorPub: types.IdentityPublicKey(pub),
		CreatedAt: created, Salt: salt, Start: start,
	}
	sig, err := b.cfg.Sign(gen.CanonicalHash())
	if err != nil || len(sig) != len(gen.Signature) {
		return GroupInfo{}, errors.New("app: could not sign the group")
	}
	copy(gen.Signature[:], sig)
	if err := groups.VerifyGenesis(gen); err != nil {
		return GroupInfo{}, err
	}
	rec := groupRec{Genesis: gen, Joined: gen.CreatedAt}
	if err := b.put(rec); err != nil {
		return GroupInfo{}, err
	}
	c := convlog.Group(gen.GroupID)
	if err := cv.Log().Open(c); err != nil {
		b.forget(gen.GroupID)
		return GroupInfo{}, err
	}
	if _, _, err := cv.Log().AppendKept(c, convlog.Draft{Kind: convlog.KindMember, Body: body, TsMs: created}); err != nil {
		b.forget(gen.GroupID)
		_ = cv.Log().Drop(c)
		return GroupInfo{}, err
	}
	a.publishProfile(ctx, gen.GroupID) // our name in the space we have just made
	return a.info(cv, c, rec), nil
}

// Groups lists the groups this node keeps, the newest first.
func (a *App) Groups() ([]GroupInfo, error) {
	b, cv, err := a.groupEnv()
	if err != nil {
		return nil, err
	}
	var out []GroupInfo
	for _, id := range b.ids() {
		r, ok := b.rec(id)
		if !ok {
			continue
		}
		c := convlog.Group(id)
		if cv.Log().Open(c) != nil {
			continue
		}
		gi := a.info(cv, c, r)
		if gi.Pending && a.cfg.Clock.Now().Unix() >= r.dropAt() {
			// nobody answered, and the end of the wait was there to see: the entry goes (a refusal is
			// never told)
			b.forget(id)
			a.dropRequests(id)
			_ = cv.Log().Drop(c)
			continue
		}
		out = append(out, gi)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Created != out[j].Created {
			return out[i].Created > out[j].Created
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// GroupInfoOf is one group's line.
func (a *App) GroupInfoOf(id string) (GroupInfo, error) {
	_, cv, c, r, err := a.grp(id)
	if err != nil {
		return GroupInfo{}, err
	}
	return a.info(cv, c, r), nil
}

// LeaveGroup leaves a group. The owner hands the group over first (GroupTransfer) unless they are
// alone in it.
func (a *App) LeaveGroup(ctx context.Context, id string) error {
	b, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	if cv.Log().Closed(c) {
		// a closed group takes no more events: leaving it is deleting the archive here
		b.forget(id)
		a.dropRequests(id)
		a.dropDrafts("g:" + id)
		a.cancelOffersIn(id)
		return cv.Log().Drop(c)
	}
	self := cv.Log().Self()
	members := cv.Log().Members(c)
	in := false
	for _, m := range members {
		if m.Peer != self {
			continue
		}
		in = true
		if m.Role.Rank >= 100 && len(members) > 1 {
			return ErrOwnerStays
		}
	}
	if in && len(members) > 1 {
		raw, err := a.memberEvent(cv, c, &convlog.MemberBody{Action: convlog.MemberRemove, Member: a.selfPubBytes()})
		if err != nil {
			return err
		}
		a.publishGroup(ctx, cv, c, raw)
	}
	b.forget(id)
	a.dropRequests(id)
	a.dropDrafts("g:" + id)
	a.cancelOffersIn(id)
	return cv.Log().Drop(c)
}

// ForgetGroup removes a group from this node: for an owner alone in it, a removed or banned member,
// or a newcomer who was never let in. A member leaves (LeaveGroup).
func (a *App) ForgetGroup(id string) error {
	b, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	if cv.Log().Participant(c, cv.Log().Self()) && len(cv.Log().Members(c)) > 1 && !cv.Log().Closed(c) {
		return ErrStillIn
	}
	b.forget(id)
	a.dropRequests(id)
	a.dropDrafts("g:" + id)
	a.cancelOffersIn(id)
	return cv.Log().Drop(c)
}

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

// ---- channels ------------------------------------------------------------------------------------------------

func specOf(ch convlog.Channel) convlog.ChannelSpec {
	return convlog.ChannelSpec{ID: ch.ID, Name: ch.Name, Topic: ch.Topic, Parent: ch.Parent, Open: ch.Open, Voice: ch.Voice,
		ReadOnly: ch.ReadOnly, Broadcast: ch.Broadcast, Category: ch.Category, Position: ch.Position, SlowSecs: ch.SlowSecs, Overrides: ch.Overrides}
}

// GroupChannels lists the channels and categories of a group (not the main channel, not removed ones).
func (a *App) GroupChannels(id string) ([]convlog.Channel, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return nil, err
	}
	var out []convlog.Channel
	for _, ch := range cv.Log().Channels(c) {
		if !ch.Removed && ch.ID != "" {
			out = append(out, ch)
		}
	}
	return out, nil
}

func (a *App) saveChannel(ctx context.Context, cv Convs, c convlog.Conv, s convlog.ChannelSpec) (convlog.Channel, error) {
	raw, _, err := cv.Log().AppendChannel(c, s)
	if err != nil {
		if errors.Is(err, convlog.ErrBadBody) {
			return convlog.Channel{}, ErrChannelRequest
		}
		return convlog.Channel{}, rightErr(err)
	}
	a.publishGroup(ctx, cv, c, raw)
	ch, _ := cv.Log().ChannelOf(c, s.ID)
	return ch, nil
}

// GroupChannelSave makes or changes a channel or a category. A new one may come with no id at all:
// the core mints one, as the protocol-1 backend does, so a client never invents an identifier. A
// channel that exists keeps its id and its kind (a text channel stays text, a room a room), and a
// category is never a room and sits in no category.
func (a *App) GroupChannelSave(ctx context.Context, id string, s convlog.ChannelSpec) (convlog.Channel, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return convlog.Channel{}, err
	}
	if s.ID == "" {
		b := make([]byte, 6)
		if _, err := rand.Read(b); err != nil {
			return convlog.Channel{}, err
		}
		s.ID = "c" + hex.EncodeToString(b)
		next := int32(0) // one past the highest live position of its kind: after removals too
		for _, ch := range cv.Log().Channels(c) {
			if ch.ID != "" && !ch.Removed && sameKind(ch, convlog.Channel{Voice: s.Voice, Category: s.Category}) && ch.Position+1 > next {
				next = ch.Position + 1
			}
		}
		s.Position = next // a new one goes to the end of its kind
	} else if cur, ok := cv.Log().ChannelOf(c, s.ID); ok && !cur.Removed {
		s.Voice, s.Category = cur.Voice, cur.Category
	}
	if s.Category {
		s.Voice, s.Parent, s.ReadOnly, s.Broadcast, s.SlowSecs = false, "", false, false, 0
	}
	if !channelLineOK(s.Name) || !channelLineOK(s.Topic) {
		return convlog.Channel{}, ErrChannelRequest // refused before anything is written
	}
	return a.saveChannel(ctx, cv, c, s)
}

// channelLineOK: a channel name or topic is one line of text, with no line break and no control
// character (the window sends it so; the receiving side checks only its length and UTF-8).
func channelLineOK(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// GroupChannelRemove removes a channel or a category.
func (a *App) GroupChannelRemove(ctx context.Context, id, ch string) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	cur, ok := cv.Log().ChannelOf(c, ch)
	if !ok || cur.Removed || ch == "" {
		return ErrRequest
	}
	s := specOf(cur)
	s.Remove = true
	_, err = a.saveChannel(ctx, cv, c, s)
	return err
}

func sameKind(x, y convlog.Channel) bool { return x.Voice == y.Voice && x.Category == y.Category }

// GroupChannelMove puts a channel at index among the channels of its kind.
func (a *App) GroupChannelMove(ctx context.Context, id, ch string, index int) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	cur, ok := cv.Log().ChannelOf(c, ch)
	if !ok || cur.Removed || ch == "" || index < 0 {
		return ErrRequest
	}
	var sibs []convlog.Channel
	for _, x := range cv.Log().Channels(c) {
		if x.ID != "" && x.ID != ch && !x.Removed && sameKind(x, cur) {
			sibs = append(sibs, x)
		}
	}
	sort.SliceStable(sibs, func(i, j int) bool {
		if sibs[i].Position != sibs[j].Position {
			return sibs[i].Position < sibs[j].Position
		}
		return sibs[i].Created < sibs[j].Created
	})
	if index > len(sibs) {
		index = len(sibs)
	}
	order := append(append(append([]convlog.Channel{}, sibs[:index]...), cur), sibs[index:]...)
	for i, x := range order {
		if int(x.Position) == i && x.ID != ch {
			continue
		}
		s := specOf(x)
		s.Position = int32(i)
		if _, err := a.saveChannel(ctx, cv, c, s); err != nil {
			return err
		}
	}
	return nil
}

// GroupChannelPlace puts a channel in a category ("" takes it out of any).
func (a *App) GroupChannelPlace(ctx context.Context, id, ch, parent string) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	cur, ok := cv.Log().ChannelOf(c, ch)
	if !ok || cur.Removed || cur.Category {
		return ErrRequest
	}
	if parent != "" {
		p, ok := cv.Log().ChannelOf(c, parent)
		if !ok || p.Removed || !p.Category {
			return ErrRequest
		}
	}
	s := specOf(cur)
	s.Parent = parent
	_, err = a.saveChannel(ctx, cv, c, s)
	return err
}

// GroupCategoriesSetup makes a text and a voice category (once) and puts the channels that sit in
// none under the one of their kind. It returns the ids of the two categories.
func (a *App) GroupCategoriesSetup(ctx context.Context, id, text, voice string) ([]string, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return nil, err
	}
	ids := []string{"cat-text", "cat-voice"}
	for i, name := range []string{text, voice} {
		if cur, ok := cv.Log().ChannelOf(c, ids[i]); ok && !cur.Removed {
			continue
		}
		if _, err := a.saveChannel(ctx, cv, c, convlog.ChannelSpec{ID: ids[i], Name: name, Category: true, Position: int32(i)}); err != nil {
			return nil, err
		}
	}
	for _, x := range cv.Log().Channels(c) {
		if x.ID == "" || x.Removed || x.Category || x.Parent != "" {
			continue
		}
		parent := ids[0]
		if x.Voice {
			parent = ids[1]
		}
		s := specOf(x)
		s.Parent = parent
		if _, err := a.saveChannel(ctx, cv, c, s); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// GroupMainChannel is the main channel's settings.
func (a *App) GroupMainChannel(id string) (convlog.Channel, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return convlog.Channel{}, err
	}
	return cv.Log().MainChannel(c), nil
}

// GroupMainChannelSave changes the main channel's settings (name, topic, slow mode, overrides).
func (a *App) GroupMainChannelSave(ctx context.Context, id string, s convlog.ChannelSpec) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	s.ID, s.Voice, s.Remove, s.Category = "", false, false, false
	_, err = a.saveChannel(ctx, cv, c, s)
	return err
}

// GroupPhoto sets the group's picture.
func (a *App) GroupPhoto(ctx context.Context, id string, photo []byte) error {
	if len(photo) > GroupPhotoMax {
		return ErrPhotoTooBig
	}
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	raw, _, err := cv.Log().AppendGroupPhoto(c, photo)
	if err != nil {
		if errors.Is(err, convlog.ErrBadBody) {
			return ErrRequest
		}
		return rightErr(err)
	}
	a.publishGroup(ctx, cv, c, raw)
	return nil
}

// ChatThreads lists the messages of a chat that have comments, the most recently active first.
func (a *App) ChatThreads(ctx context.Context, ref ChatRef) ([]convlog.Message, error) {
	c, err := a.resolve(ctx, ref, false)
	if err != nil {
		return nil, err
	}
	cv, _ := a.convs()
	return a.dress(cv.Log().Threads(c, ref.Channel, 0)), nil
}

// ChatThreadTitle names the thread under root.
func (a *App) ChatThreadTitle(ctx context.Context, ref ChatRef, root, title string) error {
	return a.chatOp(ctx, ref, root, func(l *convlog.Log, c convlog.Conv, t convlog.EventID) ([]byte, error) {
		raw, _, err := l.AppendThreadTitle(c, t, title)
		return raw, err
	})
}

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
	inviteMu.Lock()
	full := activeInvites(cv, c, now.Unix()) >= MaxActiveInvites
	inviteMu.Unlock()
	if full {
		return GroupInvite{}, ErrTooManyInvites // asked before a way is made for nothing
	}
	exp := now.Add(s.TTL).Unix()
	var way *inviteWay
	if !s.noWay {
		// it waits for the entry node: not under inviteMu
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
	inviteMu.Lock()
	defer inviteMu.Unlock()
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
	return raw, countInviteLocked(id, now), nil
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

// joinMsg is what a newcomer sends the maker of an invitation.
type joinMsg struct {
	V     int    `json:"v"`
	Group string `json:"g"`
	Nonce string `json:"n"`
	Pub   string `json:"p"`
}

func (a *App) sendJoin(ctx context.Context, to [32]byte, m joinMsg) ([16]byte, error) {
	if a.cfg.Chat == nil {
		return [16]byte{}, errors.New("app: no chat service")
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return [16]byte{}, err
	}
	return a.cfg.Chat.Send(ctx, convsync.NodeOf(to), &chatpb.PersonalMessageProto{Metadata: joinPrefix + string(raw)})
}

// chatOutbox says where a message of ours is (*chat.Service).
type chatOutbox interface {
	Status(id [16]byte) (chat.State, bool)
}

// stillQueued says whether the join message sent last to a key waits in the outbox. chat/2 repeats the
// delivery of a queued message by itself, for a week: another copy would only fill its bounded queue.
func (a *App) stillQueued(r groupRec, to string) bool {
	out, ok := a.cfg.Chat.(chatOutbox)
	if !ok {
		return false
	}
	raw, err := hex.DecodeString(r.Asks[to])
	if err != nil || len(raw) != 16 {
		return false
	}
	st, known := out.Status([16]byte(raw))
	return known && (st == chat.StateWaiting || st == chat.StateMailbox || st == chat.StateStale)
}

// askToJoin sends the join message to everybody the link names who may let us in: the maker of the
// invitation, the creator of the group and those whose admission queue it carries (one message for
// each key), whichever of them is there. A key whose last copy is still queued gets no other. It reports whether a message was taken
// for sending.
func (a *App) askToJoin(ctx context.Context, r groupRec) bool {
	self := a.cfg.Groups.cfg.Pub
	m := joinMsg{V: 1, Group: r.Genesis.GroupID, Nonce: r.Via, Pub: hex.EncodeToString(self[:])}
	var to [][32]byte
	if issuer, ok := keyOfHex(r.Issuer); ok && issuer != self {
		to = append(to, issuer)
	}
	if creator := [32]byte(r.Genesis.CreatorPub); creator != self && (len(to) == 0 || to[0] != creator) {
		to = append(to, creator)
	}
	for _, q := range r.Queues {
		if k, ok := keyOfHex(q.K); ok && k != self && !slices.Contains(to, k) {
			to = append(to, k)
		}
	}
	a.offerQueues(ctx, r.Queues) // the way into their queues, before anything is sent
	sent := false
	for _, k := range to {
		key := hex.EncodeToString(k[:])
		if !r.waitOver(a.cfg.Clock.Now()) && a.stillQueued(r, key) { // after the term the earlier ask is no reason to keep quiet
			continue
		}
		if id, err := a.sendJoin(ctx, k, m); err == nil {
			a.cfg.Groups.noteAsk(r.Genesis.GroupID, r.Via, key, hex.EncodeToString(id[:]))
			sent = true
		}
	}
	return sent
}

// JoinGroup joins a group by an invitation link. The link is checked here (form, signature, term:
// ErrInvite, one error for all); the group's members decide the rest and say nothing back when they
// refuse, so a revoked invitation and one used up look the same to the newcomer: the group is listed
// as pending and nothing comes (AD20). A ban gets one refusal without detail (JOIN-REFUSE-NAMED-1).
func (a *App) JoinGroup(ctx context.Context, link string) (GroupInfo, error) {
	b, cv, err := a.groupEnv()
	if err != nil {
		return GroupInfo{}, err
	}
	p, err := b.parseInvite(link)
	if err != nil {
		return GroupInfo{}, err
	}
	if p.Exp <= a.cfg.Clock.Now().Unix() {
		return GroupInfo{}, ErrInviteExpired
	}
	// the way to the maker, before anything is sent to it
	if err := a.useInviteWay(p); err != nil {
		return GroupInfo{}, err
	}
	id := p.Genesis.GroupID
	c := convlog.Group(id)
	if old, ok := b.rec(id); ok && cv.Log().Participant(c, cv.Log().Self()) {
		return a.info(cv, c, old), nil
	}
	rec := groupRec{Genesis: p.Genesis, Joined: a.cfg.Clock.Now().UnixMilli(), Via: p.Nonce, Issuer: p.Issuer, Until: p.Exp, Approval: p.Approval, Queues: p.Q}
	if old, ok := b.rec(id); ok && old.Via == p.Nonce {
		rec.Asks = old.Asks // the same link again: its message may still wait to go
	}
	if err := b.put(rec); err != nil {
		return GroupInfo{}, err
	}
	if err := cv.Log().Open(c); err != nil {
		return GroupInfo{}, err
	}
	if _, known := cv.Log().InviteOf(c, p.Nonce); !p.Approval && cv.Log().HasRoster(c) && known && a.joinNow(ctx, b, cv, c) {
		// the history and the invitation are here already (we were in before): the join is written
		// now, the members weigh it
	} else {
		// not written here: our copy may still hold a ban whose lifting never reached us (the banned
		// get no members' events), so the maker decides, and holds the lifted ban
		a.noteJoinAsked(id)
		a.askToJoin(ctx, rec)
		a.planEarlyAsks(id)
	}
	if bannedHere(cv, c) && !a.waitLetBack(ctx, cv, c) {
		return GroupInfo{}, ErrRemovedHere
	}
	rec, _ = b.rec(id)
	return a.info(cv, c, rec), nil
}

// joinNow writes our own join event, once per invitation we took, and sends it to the members. It
// reports whether the join was written: a refusal (our copy holds a ban) is silent here and leaves
// the join unclaimed, so that the maker can be asked instead.
func (a *App) joinNow(ctx context.Context, b *GroupBook, cv Convs, c convlog.Conv) bool {
	if cv.Log().Closed(c) {
		return false
	}
	r, ok := b.claimJoin(c.Group)
	if !ok {
		return false
	}
	raw, err := a.memberEvent(cv, c, &convlog.MemberBody{Action: convlog.MemberJoin, Member: a.selfPubBytes(), Via: r.Via})
	if err != nil {
		b.unclaimJoin(c.Group)
		return false
	}
	a.publishGroup(ctx, cv, c, raw)
	a.publishProfile(ctx, c.Group) // our own name, in the space we have just come into
	// our own list may not name the one who let us in (we were removed once): they get it directly
	if p, ok := keyOfHex(r.Issuer); ok {
		a.sendEvent(ctx, p, raw)
	}
	return true
}

// hello opens a sync with a peer when the engine can.
func (a *App) hello(ctx context.Context, cv Convs, pub [32]byte) {
	if h, ok := cv.(interface {
		Hello(context.Context, [32]byte) error
	}); ok {
		_ = h.Hello(ctx, pub)
	}
}

// handOver sends a newcomer what the group's log holds, so that it knows who is in and what they may do.
func (a *App) handOver(ctx context.Context, cv Convs, c convlog.Conv, pub [32]byte) {
	if a.cfg.Chat == nil {
		return
	}
	for _, raw := range a.history(cv, c) {
		a.sendEvent(ctx, pub, raw)
	}
	a.hello(ctx, cv, pub)
}

// handHistory is the history of a group as it was read for a newcomer.
type handHistory struct {
	raws [][]byte
	kept int // the events the log held then
	at   time.Time
}

// history is what a newcomer is handed of the group's log. Those who come together share it: it is read again when the log
// holds another number of events, and after historyFor. What one of them misses, the sync brings.
func (a *App) history(cv Convs, c convlog.Conv) [][]byte {
	kept, now := cv.Log().Kept(c), a.cfg.Clock.Now()
	a.hmu.Lock()
	h, ok := a.handHist[c.Group]
	a.hmu.Unlock()
	if ok && h.kept == kept && now.Sub(h.at) < historyFor {
		return h.raws
	}
	h = handHistory{raws: cv.Log().Export(c, handOverBytes), kept: kept, at: now}
	a.hmu.Lock()
	defer a.hmu.Unlock()
	if a.handHist == nil {
		a.handHist = map[string]handHistory{}
	}
	a.handHist[c.Group] = h
	a.handRead++
	return h.raws
}

// dropOldHistoriesLocked lets go of the histories nobody will be handed any more. a.hmu is held.
func (a *App) dropOldHistoriesLocked(now time.Time) {
	for g, h := range a.handHist {
		if now.Sub(h.at) >= historyFor {
			delete(a.handHist, g)
		}
	}
}

// joinAllowed says whether the newcomer pub may still be answered on the word of m: the group is here
// and open, the invitation holds and the newcomer is not banned.
func (a *App) joinAllowed(m joinMsg, pub [32]byte) (Convs, convlog.Conv, convlog.Invite, bool) {
	cv, c, inv, ok, banned := a.joinCheck(m, pub)
	return cv, c, inv, ok && !banned
}

// joinCheck is joinAllowed that tells a ban apart: ok says the group is here and open and the invitation
// holds, banned that the newcomer is banned. Only a request that is right in everything but the ban may be refused.
func (a *App) joinCheck(m joinMsg, pub [32]byte) (cv Convs, c convlog.Conv, inv convlog.Invite, ok, banned bool) {
	b, cv, err := a.groupEnv()
	if err != nil {
		return nil, c, inv, false, false
	}
	if _, ok := b.rec(m.Group); !ok {
		return nil, c, inv, false, false
	}
	c = convlog.Group(m.Group)
	l := cv.Log()
	if l.Open(c) != nil || !l.Participant(c, l.Self()) || l.Closed(c) {
		return nil, c, inv, false, false // a closed group lets nobody in and hands nothing over
	}
	inv, ok = l.InviteOf(c, m.Nonce)
	if !ok || inv.Spent() || inv.Exp <= a.cfg.Clock.Now().Unix() {
		return nil, c, inv, false, false
	}
	peer := types.PeerPubKeyToID(pub)
	for _, x := range l.Banned(c) {
		if x.Peer == peer {
			return cv, c, inv, true, true
		}
	}
	return cv, c, inv, true, false
}

// refuseMsg is the refusal of an admission: it names the invitation it answers and nothing else, no
// word of a ban or of who decided.
type refuseMsg struct {
	V     int    `json:"v"`
	Group string `json:"g"`
	Nonce string `json:"n"`
}

// refusals is what one key was refused for one group in the window that began at from.
type refusals struct {
	from, last time.Time
	n          int
}

// refuseJoin tells a banned newcomer that it is not let in, within the limit of refuseMost.
func (a *App) refuseJoin(ctx context.Context, m joinMsg, pub [32]byte) {
	if a.cfg.Chat == nil {
		return
	}
	now := a.cfg.Clock.Now()
	key := m.Group + "/" + hex.EncodeToString(pub[:])
	a.hmu.Lock()
	r, ok := a.refused[key]
	if !ok || now.Sub(r.from) >= refuseEvery {
		r = refusals{from: now}
	} else if r.n >= refuseMost || now.Sub(r.last) < refuseGap {
		a.hmu.Unlock()
		return
	}
	if a.refused == nil || len(a.refused) >= maxHanded {
		for k, x := range a.refused {
			if now.Sub(x.from) >= refuseEvery {
				delete(a.refused, k)
			}
		}
		if a.refused == nil || len(a.refused) >= maxHanded {
			a.refused = map[string]refusals{}
		}
	}
	r.last, r.n = now, r.n+1
	a.refused[key] = r
	a.hmu.Unlock()
	raw, err := json.Marshal(refuseMsg{V: 1, Group: m.Group, Nonce: m.Nonce})
	if err != nil {
		return
	}
	_, _ = a.cfg.Chat.Send(ctx, convsync.NodeOf(pub), &chatpb.PersonalMessageProto{Metadata: refusePrefix + string(raw)})
}

// forgetRefusals drops the count of the refusals that went to a key: after its ban is lifted, a new one
// is answered from the beginning.
func (a *App) forgetRefusals(group string, pub [32]byte) {
	a.hmu.Lock()
	defer a.hmu.Unlock()
	delete(a.refused, group+"/"+hex.EncodeToString(pub[:]))
}

// onRefusal takes the refusal of an admission. It counts only when it comes from the maker of the
// invitation or, for a link with approval, from another the join message went to; it names the
// invitation we hold and we are not in: then the wait is over.
func (a *App) onRefusal(from [32]byte, md string) {
	b, cv, err := a.groupEnv()
	if err != nil || len(md) > maxJoinMsg {
		return
	}
	var m refuseMsg
	if json.Unmarshal([]byte(md[len(refusePrefix):]), &m) != nil || m.V != 1 {
		return
	}
	r, ok := b.rec(m.Group)
	if !ok || r.pendingUntil() == 0 || r.Via != m.Nonce {
		return
	}
	asked := false
	if issuer, ok := keyOfHex(r.Issuer); ok && convsync.NodeOf(issuer) == from {
		asked = true
	}
	if r.Approval {
		if creator := [32]byte(r.Genesis.CreatorPub); convsync.NodeOf(creator) == from {
			asked = true
		}
		for _, q := range r.Queues {
			if k, ok := keyOfHex(q.K); ok && convsync.NodeOf(k) == from {
				asked = true
			}
		}
	}
	c := convlog.Group(m.Group)
	if !asked || cv.Log().Open(c) != nil || cv.Log().Participant(c, cv.Log().Self()) {
		return
	}
	b.markEnded(m.Group, "refused")
	a.noteRefusedHere(m.Group, m.Nonce)
}

// noteRefusedHere keeps that this node was refused a link of a group, also when its line is removed:
// the next attempt by the same link within refuseEvery names the reason at once. Another link may be the
// word of a lifted ban, so it starts as any other.
func (a *App) noteRefusedHere(group, nonce string) {
	now := a.cfg.Clock.Now()
	a.hmu.Lock()
	defer a.hmu.Unlock()
	if a.refusedHere == nil {
		a.refusedHere = map[string]time.Time{}
	}
	for g, t := range a.refusedHere {
		if now.Sub(t) >= refuseEvery {
			delete(a.refusedHere, g)
		}
	}
	a.refusedHere[group+"/"+nonce] = now
}

func (a *App) forgetRefusedHere(group string) {
	a.hmu.Lock()
	defer a.hmu.Unlock()
	for k := range a.refusedHere {
		if strings.HasPrefix(k, group+"/") {
			delete(a.refusedHere, k)
		}
	}
}

func (a *App) refusedLately(group, nonce string) bool {
	a.hmu.Lock()
	defer a.hmu.Unlock()
	t, ok := a.refusedHere[group+"/"+nonce]
	return ok && a.cfg.Clock.Now().Sub(t) < refuseEvery
}

// needsApproval says whether a request by inv waits for a person's decision: the link asks for one
// and pub is not in the group.
func needsApproval(cv Convs, c convlog.Conv, inv convlog.Invite, pub [32]byte) bool {
	return inv.Approval && !isMember(cv, c, pub)
}

// isMember says whether pub is in the group.
func isMember(cv Convs, c convlog.Conv, pub [32]byte) bool {
	return cv.Log().Participant(c, types.PeerPubKeyToID(pub))
}

// OnGroupMessage takes a join message of chat/2 (a newcomer's request to the maker of an invitation);
// it reports whether the message was one, so that it is not shown as a chat message. Wire it where
// the runtime takes chat/2 messages, after the conversation engine. Every refusal is silence.
func (a *App) OnGroupMessage(ctx context.Context, from [32]byte, pm *chatpb.PersonalMessageProto) bool {
	md := pm.GetMetadata()
	if strings.HasPrefix(md, refusePrefix) {
		a.onRefusal(from, md)
		return true
	}
	if !strings.HasPrefix(md, joinPrefix) {
		return false
	}
	if _, _, err := a.groupEnv(); err != nil || len(md) > maxJoinMsg {
		return true
	}
	var m joinMsg
	if json.Unmarshal([]byte(md[len(joinPrefix):]), &m) != nil || m.V != 1 {
		return true
	}
	pub, ok := keyOfHex(m.Pub)
	if !ok || convsync.NodeOf(pub) != from {
		return true
	}
	cv, c, inv, ok, banned := a.joinCheck(m, pub)
	if ok && banned {
		a.refuseJoin(ctx, m, pub)
		return true
	}
	if !ok {
		return true
	}
	switch {
	case needsApproval(cv, c, inv, pub):
		a.noteRequest(c, pub, inv)
	case a.handOrQueue(m, pub, isMember(cv, c, pub)): // a participant too: a device that lost its copy
		a.handOver(ctx, cv, c, pub)
	default:
		a.serveJoinQueue(ctx)
	}
	return true
}

func (a *App) forgetHanded(group string, pub [32]byte) {
	a.hmu.Lock()
	delete(a.handed, group+"/"+hex.EncodeToString(pub[:]))
	a.hmu.Unlock()
}

// handBucket is what a group may hand over now, kept as the time that earned it: handOverCost for each hand-over.
type handBucket struct {
	earned time.Duration
	at     time.Time
}

// takeHandOverLocked takes one hand-over from the group's bucket: handOverBurst at most are kept, and one more is earned every
// handOverCost. a.hmu is held. There is one bucket per group this node keeps.
func (a *App) takeHandOverLocked(group string, now time.Time) bool {
	const full = handOverBurst * handOverCost
	if a.handRate == nil {
		a.handRate = map[string]*handBucket{}
	}
	b := a.handRate[group]
	if b == nil {
		b = &handBucket{earned: full, at: now}
		a.handRate[group] = b
	}
	if d := now.Sub(b.at); d > 0 {
		b.earned = min(full, b.earned+min(d, full))
		b.at = now
	}
	if b.earned < handOverCost {
		return false
	}
	b.earned -= handOverCost
	return true
}

// ---- join requests -------------------------------------------------------------------------------------------

type requestRec struct {
	Pub   string `json:"pub"`
	TS    int64  `json:"ts"`
	Via   string `json:"via"`
	Label string `json:"label,omitempty"`
}

func requestKey(group, node string) []byte { return []byte(requestPrefix + group + "/" + node) }

func declinedKey(group, node, nonce string) []byte {
	return []byte(declinedPrefix + group + "/" + node + "/" + nonce)
}

// declined says whether the request of node by this invitation was declined within requestTTL.
func (a *App) declined(group, node, nonce string) bool {
	raw, err := a.cfg.Store.Get(declinedKey(group, node, nonce))
	if err != nil {
		return false
	}
	ts, err := strconv.ParseInt(string(raw), 10, 64)
	return err == nil && !a.expired(ts)
}

// noteRequest keeps a newcomer's request when we may decide on it.
func (a *App) noteRequest(c convlog.Conv, pub [32]byte, inv convlog.Invite) {
	l := a.cfg.Convs.Log()
	if !l.RightsOf(c, l.Self()).Roles {
		return
	}
	if a.keepRequest(c.Group, pub, inv) {
		a.emitGroup(GroupEvent{Kind: "requests", Group: c.Group, From: nodeHexOfPub(pub)})
	}
}

// keepRequest writes a request within the limits and reports whether it is a new one. The limits are
// counted and the request written in one step: join messages come in on many streams at once.
func (a *App) keepRequest(group string, pub [32]byte, inv convlog.Invite) bool {
	a.reqMu.Lock()
	defer a.reqMu.Unlock()
	if a.declined(group, nodeHexOfPub(pub), inv.N) {
		return false
	}
	prefix := []byte(requestPrefix + group + "/")
	key := requestKey(group, nodeHexOfPub(pub))
	es, err := a.cfg.Store.Scan(prefix, maxJoinRequests)
	if err != nil || len(es) >= maxJoinRequests {
		return false
	}
	ofInvite := 0
	for _, e := range es {
		var r requestRec
		if json.Unmarshal(e.Value, &r) == nil && r.Via == inv.N && !a.expired(r.TS) {
			ofInvite++
		}
	}
	if ofInvite >= maxRequestsPerInvite {
		return false
	}
	if old, err := a.cfg.Store.Get(key); err == nil {
		var r requestRec
		if json.Unmarshal(old, &r) == nil && !a.expired(r.TS) {
			return false
		}
	}
	raw, err := json.Marshal(requestRec{Pub: hex.EncodeToString(pub[:]), TS: a.cfg.Clock.Now().Unix(), Via: inv.N, Label: inv.Label})
	return err == nil && a.cfg.Store.PutTTL(key, raw, requestTTL) == nil
}

// declineRequest keeps the word that the request was declined and drops it.
func (a *App) declineRequest(group, node, via string) error {
	a.reqMu.Lock()
	defer a.reqMu.Unlock()
	ts := []byte(strconv.FormatInt(a.cfg.Clock.Now().Unix(), 10))
	if err := a.cfg.Store.PutTTL(declinedKey(group, node, via), ts, requestTTL); err != nil {
		return err
	}
	return a.cfg.Store.Delete(requestKey(group, node))
}

// expired tells whether a request made at ts (unix seconds) has waited too long.
func (a *App) expired(ts int64) bool {
	return a.cfg.Clock.Now().Sub(time.Unix(ts, 0)) >= requestTTL
}

func (a *App) dropRequests(group string) {
	for _, prefix := range []string{requestPrefix, declinedPrefix} {
		es, err := a.cfg.Store.Scan([]byte(prefix+group+"/"), maxJoinRequests)
		if err != nil {
			continue
		}
		for _, e := range es {
			_ = a.cfg.Store.Delete(e.Key)
		}
	}
}

// GroupJoinRequests lists the newcomers waiting for a decision, the oldest first.
func (a *App) GroupJoinRequests(id string) ([]JoinRequest, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return nil, err
	}
	es, err := a.cfg.Store.Scan([]byte(requestPrefix+id+"/"), maxJoinRequests)
	if err != nil {
		return nil, err
	}
	var out []JoinRequest
	for _, e := range es {
		var r requestRec
		if json.Unmarshal(e.Value, &r) != nil {
			continue
		}
		if a.expired(r.TS) {
			_ = a.cfg.Store.Delete(e.Key)
			continue
		}
		pub, ok := keyOfHex(r.Pub)
		if !ok {
			continue
		}
		if cv.Log().Participant(c, types.PeerPubKeyToID(pub)) {
			_ = a.cfg.Store.Delete(e.Key) // somebody else who may let in did
			continue
		}
		name, avatar := a.spaceProfile(types.PeerPubKeyToID(pub))
		out = append(out, JoinRequest{Node: nodeHexOfPub(pub), TS: r.TS, Invite: r.Label, Name: name, Avatar: avatar})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return out, nil
}

// GroupJoinDecide accepts or declines a request. A declined newcomer is told nothing.
func (a *App) GroupJoinDecide(ctx context.Context, id, node string, accept bool) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	key := requestKey(id, node)
	raw, err := a.cfg.Store.Get(key)
	if err != nil {
		return ErrRequest
	}
	var r requestRec
	if json.Unmarshal(raw, &r) != nil {
		_ = a.cfg.Store.Delete(key)
		return ErrRequest
	}
	pub, ok := keyOfHex(r.Pub)
	if !ok || a.expired(r.TS) {
		_ = a.cfg.Store.Delete(key)
		return ErrRequest
	}
	if cv.Log().Participant(c, types.PeerPubKeyToID(pub)) {
		_ = a.cfg.Store.Delete(key) // let in already: nothing to decide
		a.emitGroup(GroupEvent{Kind: "requests", Group: id})
		return nil
	}
	if !accept {
		err := a.declineRequest(id, node, r.Via)
		a.emitGroup(GroupEvent{Kind: "requests", Group: id})
		return err
	}
	ev, err := a.memberEvent(cv, c, &convlog.MemberBody{Action: convlog.MemberJoin, Member: pub[:], Via: r.Via})
	if err != nil {
		return err
	}
	_ = a.cfg.Store.Delete(key)
	a.publishGroup(ctx, cv, c, ev)
	a.handOver(ctx, cv, c, pub)
	a.emitGroup(GroupEvent{Kind: "requests", Group: id})
	return nil
}

// ---- following the log ---------------------------------------------------------------------------------------

// onGroupChange runs when the log of a group changes: a newcomer whose history arrived writes their
// join, once.
func (a *App) onGroupChange(ch convlog.Change) {
	if ch.Conv.Kind != convlog.KindGroup {
		return
	}
	b := a.cfg.Groups
	cv := a.cfg.Convs
	l := cv.Log()
	if ch.Pixels {
		a.emitGroup(GroupEvent{Kind: "pixel", Group: ch.Conv.Group}) // the wall has to be drawn again; it is no message
	}
	if ch.Avatars {
		a.emitGroup(GroupEvent{Kind: "avatar", Group: ch.Conv.Group}) // a pose changed; it is no message
	}
	if ch.Look {
		a.emitGroup(GroupEvent{Kind: "look", Group: ch.Conv.Group}) // the look of the group changed; it is no message
	}
	if ch.Meta.Closed {
		// the owner closed the group: the members are told once; the owner, who did it, is not
		self := false
		for _, m := range l.Members(ch.Conv) {
			if m.Peer == l.Self() && m.Role.Rank >= 100 {
				self = true
			}
		}
		a.noteClosed(ch.Conv, self)
	}
	for _, m := range ch.Members {
		// leaving the group is writing one's own removal: the leaver is not told they were removed
		if len(m.Member) == 32 && types.PeerPubKeyToID(types.PeerPublicKey(m.Member)) == l.Self() && m.Author != l.Self() {
			switch m.Action {
			case convlog.MemberRemove:
				if !l.Participant(ch.Conv, l.Self()) { // a removal we have been let back in after is stale
					b.markEnded(ch.Conv.Group, "removed")
					a.dropDrafts("g:" + ch.Conv.Group)
				}
				a.emitGroup(GroupEvent{Kind: "removed", Group: ch.Conv.Group, Reason: "removed"})
			case convlog.MemberBan:
				if !l.Participant(ch.Conv, l.Self()) {
					b.markEnded(ch.Conv.Group, "banned")
					a.dropDrafts("g:" + ch.Conv.Group)
				}
				a.emitGroup(GroupEvent{Kind: "removed", Group: ch.Conv.Group, Reason: "banned"})
			}
		}
		if (m.Action == convlog.MemberJoin || m.Action == convlog.MemberRemove || m.Action == convlog.MemberBan) && len(m.Member) == 32 {
			// whatever the log says of an account answers the request it waited with, here or at
			// another who may let in: an old one must not bring a removed member back
			_ = a.cfg.Store.Delete(requestKey(ch.Conv.Group, nodeHexOfPub([32]byte(m.Member))))
		}
		if (m.Action == convlog.MemberRemove || m.Action == convlog.MemberBan || m.Action == convlog.MemberUnban) && len(m.Member) == 32 {
			a.forgetHanded(ch.Conv.Group, [32]byte(m.Member)) // who left or was unbanned may come back and be given the history again
		}
		if m.Action == convlog.MemberUnban && len(m.Member) == 32 {
			a.forgetRefusals(ch.Conv.Group, [32]byte(m.Member))
		}
	}
	// the member list itself says who left: a change that rebuilt the views names no members
	a.checkSpaceMembers(ch.Conv.Group)
	a.kickSpaces() // members and their records may have changed
	r, ok := b.rec(ch.Conv.Group)
	if ok && r.Via != "" && !r.Added && l.Participant(ch.Conv, l.Self()) {
		r.Added = true
		a.forgetRefusedHere(ch.Conv.Group)
		if b.put(r) == nil {
			a.noteJoined(ch.Conv.Group, r.Issuer)
			a.gev.mu.Lock()
			if a.gev.addedAt == nil {
				a.gev.addedAt = map[string]time.Time{}
			}
			a.gev.addedAt[ch.Conv.Group] = a.cfg.Clock.Now()
			a.gev.mu.Unlock()
			a.emitGroup(GroupEvent{Kind: "added", Group: ch.Conv.Group})
		}
	}
	if a.catchingUp(ch.Conv.Group) || len(ch.Messages) > 1 {
		for _, m := range ch.Messages {
			if !m.Mine {
				a.emitGroup(GroupEvent{Kind: "history", Group: ch.Conv.Group}) // earlier messages came in
				break
			}
		}
	}
	// the history comes in parts: an earlier stay of ours reads as being in until its removal arrives.
	// A removal that stands before the invitation we took does not answer it
	if ok && (r.JoinSent || r.Added) && !l.Participant(ch.Conv, l.Self()) &&
		(r.JoinSent && endedBefore(ch.Members, l.Self(), r.Joined) || l.RemovedBeforeInvite(ch.Conv, l.Self(), r.Via)) {
		// our join was written on a part of the history that was still coming: what undoes it here was
		// written before we took the link, so the join is written again, after it
		r, ok = b.reopenJoin(ch.Conv.Group)
	}
	if !ok || r.JoinSent || l.Participant(ch.Conv, l.Self()) || !l.HasRoster(ch.Conv) {
		return
	}
	// the join comes after the invitation in the log's order: wait until the invitation is here
	if _, ok := l.InviteOf(ch.Conv, r.Via); !ok {
		return
	}
	a.joinNow(context.Background(), b, cv, ch.Conv)
}

// endedBefore reports whether these events hold the end of an earlier stay of ours, written before we
// took the link at joined (ms): our own leaving, or the lifting of a ban. It is asked of the events that
// have just arrived, never of what the log has held for long: a removal made after we are in, and our
// own leaving now, stay final.
func endedBefore(changes []convlog.MemberChange, self types.PeerID, joined int64) bool {
	for _, m := range changes {
		if len(m.Member) != 32 || m.TS >= joined || types.PeerPubKeyToID(types.PeerPublicKey(m.Member)) != self {
			continue
		}
		if m.Action == convlog.MemberUnban || m.Action == convlog.MemberRemove && m.Author == self {
			return true
		}
	}
	return false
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

// ErrRoleRequest reports a role whose parameters are not usable (its name, its rank, its permissions).
// Apart from ErrRequest, so the window names the role, not the term of an invitation.
var ErrRoleRequest = errors.New("app: bad role")

// ErrSoundRequest reports a chat sound the receivers would refuse (its file or its reaction).
var ErrSoundRequest = errors.New("app: bad sound")
