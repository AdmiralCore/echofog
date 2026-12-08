package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// The member's own profile in the spaces and its contact permit (docs/protocol/v2/member-profile.md).

// ErrNoPermit reports a contact that the member did not allow to be added from the space: no permit,
// an expired one, or one that is not the space's.
var ErrNoPermit = errors.New("app: no contact permit")

// ErrBadProfile reports a name or a picture that the profile record does not take.
var ErrBadProfile = errors.New("app: bad profile")

const (
	keyOwnProfile  = "memprof/own"
	keyAllowSpaces = "memprof/allow"
	// permitFor is how long a permit runs from the moment it is published (member-profile.md §4).
	permitFor = 7 * 24 * time.Hour
)

type ownProfile struct {
	Name   string `json:"n"`
	Avatar []byte `json:"a,omitempty"`
}

func (a *App) ownProfile() ownProfile {
	var p ownProfile
	if raw, err := a.cfg.Store.Get([]byte(keyOwnProfile)); err == nil {
		_ = json.Unmarshal(raw, &p)
	}
	return p
}

// SetOwnProfile sets this account's name and picture in every space it is in; a change goes out half a
// minute later, with those that followed it (member_profile_window.go). An empty name publishes
// nothing in a space that holds no record of this account, and replaces a record that is there
// (shownProfile); a name or a picture the record does not take is refused. The window hands the same value at
// every start: it writes a record only into a space whose record says something else.
func (a *App) SetOwnProfile(ctx context.Context, name string, avatar []byte) error {
	if name != "" && !convlog.ValidMemberProfile(name, avatar, nil) {
		return ErrBadProfile
	}
	old := a.ownProfile()
	same := old.Name == name && bytes.Equal(old.Avatar, avatar)
	raw, err := json.Marshal(ownProfile{Name: name, Avatar: avatar})
	if err != nil {
		return err
	}
	if err := a.cfg.Store.Put([]byte(keyOwnProfile), raw); err != nil {
		return err
	}
	if same {
		a.publishMissing(ctx)
		return nil
	}
	a.contactProfileChanged() // the contacts
	a.profileChanged()        // the spaces
	return nil
}

// publishMissing writes the profile into the spaces whose record of this account differs from it.
func (a *App) publishMissing(ctx context.Context) {
	b, cv, err := a.groupEnv()
	if err != nil || a.gatheringProfile() {
		return
	}
	l := cv.Log()
	for _, id := range b.ids() {
		want, say := a.shownProfile(l, id)
		if !say {
			continue
		}
		p, ok := l.MemberProfile(convlog.Group(id), l.Self())
		if !ok || p.Name != want.Name || !bytes.Equal(p.Avatar, want.Avatar) {
			a.publishProfile(ctx, id)
		}
	}
}

// spaceProfile is the name and the picture a node published in a space this account is in too (the
// first by the space id); empty when there is none. It names a stranger who writes or asks to join.
func (a *App) spaceProfile(peer types.PeerID) (string, []byte) {
	b, cv, err := a.groupEnv()
	if err != nil {
		return "", nil
	}
	l := cv.Log()
	ids := b.ids()
	sort.Strings(ids)
	for _, id := range ids {
		g := convlog.Group(id)
		if !l.Participant(g, l.Self()) || !l.Participant(g, peer) {
			continue
		}
		if p, ok := l.MemberProfile(g, peer); ok && p.Name != "" {
			return p.Name, p.Avatar
		}
	}
	return "", nil
}

// AllowContactFromSpaces reports whether the members of the spaces may add this account as a contact
// (off by default).
func (a *App) AllowContactFromSpaces() bool {
	raw, err := a.cfg.Store.Get([]byte(keyAllowSpaces))
	return err == nil && len(raw) == 1 && raw[0] == 1
}

// SetAllowContactFromSpaces turns the setting on or off. A permit that is taken back goes out at once; the
// rest goes as a change of the profile does.
func (a *App) SetAllowContactFromSpaces(ctx context.Context, on bool) error {
	v := []byte{0}
	if on {
		v = []byte{1}
	}
	if err := a.cfg.Store.Put([]byte(keyAllowSpaces), v); err != nil {
		return err
	}
	if !on {
		a.withdrawPermits(ctx)
	}
	a.profileChanged()
	return nil
}

// withdrawPermits writes at once into every space whose record of this account carries a permit.
func (a *App) withdrawPermits(ctx context.Context) {
	b, cv, err := a.groupEnv()
	if err != nil {
		return
	}
	l := cv.Log()
	var with []string
	a.pt.write.Lock() // a record that is being written now may be about to carry one
	for _, id := range b.ids() {
		if p, ok := l.MemberProfile(convlog.Group(id), l.Self()); ok && p.Permit != nil {
			with = append(with, id)
		}
	}
	a.pt.write.Unlock()
	for _, id := range with {
		a.publishProfile(ctx, id)
	}
}

// shownProfile is what the record of this account in the space id should say; false: nothing is to be
// written. A record cannot hold an empty name (member-profile.md §2), so once one is there and the name
// is erased, it says what a list shows for a member without a name, the short ID, with no picture.
func (a *App) shownProfile(l *convlog.Log, id string) (ownProfile, bool) {
	if p := a.ownProfile(); p.Name != "" {
		return p, true
	}
	if _, ok := l.MemberProfile(convlog.Group(id), l.Self()); !ok {
		return ownProfile{}, false
	}
	node := a.selfNodeHex()
	return ownProfile{Name: node[:4] + "…" + node[len(node)-4:]}, true
}

// publishProfile writes this account's profile into one space it is in (nothing when it has no name and
// the space holds no record of it). A
// change that comes within ten minutes of the last record is held: a timer publishes the last value once
// the ten minutes are over.
func (a *App) publishProfile(ctx context.Context, id string) {
	_, cv, err := a.groupEnv()
	if err != nil {
		return
	}
	c := convlog.Group(id)
	l := cv.Log()
	if l.Closed(c) || !l.Participant(c, l.Self()) {
		return
	}
	a.pt.write.Lock()
	unlock := sync.OnceFunc(a.pt.write.Unlock)
	defer unlock()
	p, say := a.shownProfile(l, id) // under the lock: a writer ahead of this one may have said it
	if !say {
		return
	}
	now := a.cfg.Clock.Now()
	var permit *convlog.ContactPermit
	if a.AllowContactFromSpaces() {
		permit = &convlog.ContactPermit{Key: append([]byte(nil), a.selfPubBytes()...), Group: id,
			Until: now.Add(permitFor).Unix()}
	}
	// taking a permit back is never held: the ten minutes do not keep a withdrawn permit alive
	withdrawal := permit == nil
	if p, ok := l.MemberProfile(c, l.Self()); !withdrawal || !ok || p.Permit == nil {
		if last, ok := a.lastPublished(id); ok && now.Sub(last) < profileEvery+profileSlack {
			_ = a.cfg.Store.Put(dirtyKey(id), []byte{1})
			a.holdProfile(id, last.Add(profileEvery+profileSlack).Sub(now))
			return
		}
	}
	raw, _, err := l.AppendMemberProfile(c, p.Name, p.Avatar, permit)
	if err != nil {
		return
	}
	_ = a.cfg.Store.Delete(dirtyKey(id))
	a.noteLastPublished(id, now)
	// a change made since the value was read found the record not yet written, and its note may have gone
	// with the line above, or never been made when it goes back to what the record said before
	if a.profileStale(l, id) {
		_ = a.cfg.Store.Put(dirtyKey(id), []byte{1})
		a.holdProfile(id, profileEvery+profileSlack)
	}
	unlock() // sending is not part of the one record at a time
	a.publishGroup(ctx, cv, c, raw)
}

// permitLive: a permit that a contact request may use now: its end is ahead, and it is at most seven
// days from now (member-profile.md §4). A revoked or expired one does not count.
func permitLive(p *convlog.ContactPermit, now time.Time) bool {
	return convlog.PermitValid(p, now.Unix()) && p.Until <= now.Add(permitFor).Unix()
}

// autoAcceptBySpace takes a message request from a node that has a live permit from a space both are
// in: it becomes a contact without asking. Any other request waits for the person.
func (a *App) autoAcceptBySpace(c convlog.Conv, e ConvEntry) {
	if c.Kind != convlog.KindDM || !e.Request || e.Ref.ID == "" {
		return
	}
	if _, err := a.loadContact(e.Ref.ID); err == nil || !errors.Is(err, ErrNoContact) {
		return
	}
	b, cv, err := a.groupEnv()
	if err != nil {
		return
	}
	l := cv.Log()
	pub, ok := b.pubOfPeer(c.Peer)
	if !ok {
		return
	}
	now := a.cfg.Clock.Now()
	for _, id := range b.ids() {
		g := convlog.Group(id)
		if !l.Participant(g, l.Self()) || !l.Participant(g, c.Peer) {
			continue
		}
		p, ok := l.MemberProfile(g, c.Peer)
		if ok && p.Permit != nil && p.Permit.Group == id && bytes.Equal(p.Permit.Key, pub[:]) && permitLive(p.Permit, now) {
			_ = a.AcceptRequest(e.Ref.ID, "")
			return
		}
	}
}

// AddContactFromSpace adds a member of a space as a contact, when the member allowed it.
func (a *App) AddContactFromSpace(groupID, node string) error {
	b, cv, c, _, err := a.grp(groupID)
	if err != nil {
		return err
	}
	_ = b
	m, err := a.memberOf(cv, c, node)
	if err != nil {
		return err
	}
	if m.Pub == a.cfg.Groups.cfg.Pub {
		return ErrSelf // whatever the permit says
	}
	p, ok := cv.Log().MemberProfile(c, types.PeerPubKeyToID(types.PeerPublicKey(m.Pub)))
	if !ok || p.Permit == nil || p.Permit.Group != groupID || !bytes.Equal(p.Permit.Key, m.Pub[:]) || !permitLive(p.Permit, a.cfg.Clock.Now()) {
		return ErrNoPermit
	}
	added := false
	defer func() { // runs once cmu is free
		if added {
			a.addedByHand(node)
		}
	}()
	a.cmu.Lock()
	defer a.cmu.Unlock()
	if _, err := a.loadContact(node); !errors.Is(err, ErrNoContact) {
		return err // already a contact (nil), or the record cannot be read
	}
	if full, err := a.full(); err != nil {
		return err
	} else if full {
		return ErrTooManyContacts
	}
	alias := p.Name
	if alias == "" {
		alias = defaultAlias(node)
	}
	alias, err = cleanAlias(alias)
	if err != nil {
		return err
	}
	err = a.saveContact(node, contactRec{Alias: alias, Added: a.cfg.Clock.Now().Unix()})
	added = err == nil
	return err
}

// lastKey remembers when this account last published its profile in a space (the ten minutes).
func lastKey(id string) []byte  { return []byte("memprof/last/" + id) }
func dirtyKey(id string) []byte { return []byte("memprof/dirty/" + id) }

// profileEvery is the least time between two profile records of an author in a space (member-profile.md §2).
const profileEvery = 10 * time.Minute

func (a *App) lastPublished(id string) (time.Time, bool) {
	raw, err := a.cfg.Store.Get(lastKey(id))
	if err != nil || len(raw) != 8 {
		return time.Time{}, false
	}
	return time.UnixMilli(int64(binary.BigEndian.Uint64(raw))), true
}

func (a *App) noteLastPublished(id string, at time.Time) {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(at.UnixMilli()))
	_ = a.cfg.Store.Put(lastKey(id), b[:])
}

// MaintainProfiles keeps the profile records fresh: a change that waits (after a restart: no timer holds it)
// is published or timed again, and a permit that ends within two days is renewed (member-profile.md §4).
// The background loop calls it. While changes are being gathered it leaves them alone.
func (a *App) MaintainProfiles(ctx context.Context) {
	b, cv, err := a.groupEnv()
	if err != nil || a.gatheringProfile() {
		return
	}
	now := a.cfg.Clock.Now()
	for _, id := range b.ids() {
		c := convlog.Group(id)
		l := cv.Log()
		if !l.Participant(c, l.Self()) {
			continue
		}
		a.publishHeld(ctx, id)
		if p, ok := l.MemberProfile(c, l.Self()); ok && p.Permit != nil && a.AllowContactFromSpaces() &&
			p.Permit.Until-now.Unix() < int64((2*24*time.Hour)/time.Second) {
			a.publishProfile(ctx, id)
		}
	}
}
