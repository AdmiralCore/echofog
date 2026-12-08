package convlog

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/ratelimit"
	"github.com/echofog/echofog-core/internal/storage"
	"github.com/echofog/echofog-core/pkg/api/types"
	"google.golang.org/protobuf/proto"
)

var (
	// ErrStore is an event that could not be written: it may be taken another time.
	ErrStore          = errors.New("the log could not be written")
	ErrNotParticipant = errors.New("the author does not take part in this conversation")
	ErrForbidden      = errors.New("not allowed")
	ErrConvMismatch   = errors.New("the event belongs to another conversation")
	ErrClock          = errors.New("the event's clock jumps too far")
	// ErrFuture: the event is dated later than this device's clock allows; it is kept without effect and applied by
	// a rebuild once its date has come (docs/protocol/v2/event-clock.md).
	ErrFuture  = errors.New("the event is dated in the future")
	ErrBadBody = errors.New("bad event body")
	// ErrStripped: a copy without a body of an event whose body decides what it does. Not kept.
	ErrStripped = errors.New("a copy of the event without its body")
	ErrNotFound = errors.New("not found")
	// ErrQuota: the author has as many events of the sort in the conversation as they may.
	ErrQuota = errors.New("quota of events of one author reached")
)

// maxEmojiPerMessage bounds the distinct reactions on one message.
const maxEmojiPerMessage = 64

// Change is what one applied event changed, for the app.
type Change struct {
	Conv     Conv
	Meta     Meta
	Messages []Message // messages whose state changed, resolved
	// Rev grows with every change of the log; listeners called concurrently can drop a change
	// older than one they already have.
	Rev uint64
	// Rebuilt: the whole conversation was computed again (a membership change); reload it.
	Rebuilt bool
	// Members are the membership events this change applied that were allowed: what the group
	// service has to follow (a removal or a ban takes the member's keys away).
	Members []MemberChange
	// Pixels: a record of the pixel wall changed (the wall has to be drawn again). It is not a message.
	Pixels bool
	// Avatars: a pose of a member's avatar set changed (the set has to be read again). It is not a message.
	Avatars bool
	// Info: the group's name, description or picture changed. It is not a message.
	Info bool
	// Look: the look (the preset) of the group changed. It is not a message.
	Look bool
}

// MemberChange is one allowed membership event of a group's log.
type MemberChange struct {
	Author types.PeerID
	Member []byte // 32-byte identity public key (empty for a roster)
	Action uint32
	TS     int64 // the author's clock when the event was written, ms
}

// nextRev numbers a change. Call with l.mu held, so the numbers follow the order of the writes.
func (l *Log) nextRev() uint64 { return atomic.AddUint64(&l.rev, 1) }

// Log keeps the conversation logs of one account.
type Log struct {
	st      storage.Storage
	self    types.PeerID
	selfHex string
	selfPub []byte
	sign    func([]byte) ([]byte, error)
	now     func() time.Time
	guard   atomic.Pointer[func() error]  // see SetWriteGuard
	lane    atomic.Pointer[func() []byte] // see SetLane
	// see SetDeviceSigner
	deviceSign atomic.Pointer[func([]byte) ([]byte, error)]
	recomputed map[string][]time.Time // see mayRecompute

	mu sync.Mutex
	// views is held for writing while a rebuild writes a conversation's views again. Readers
	// that go to storage without mu hold it for reading, so they never see the gap between the
	// old views going and the new ones coming (a message just sent would be missing). Taken
	// after mu, never the other way round.
	views     sync.RWMutex
	rules     atomic.Value // rulesBox
	limits    atomic.Value // sizeLimits
	oversize  atomic.Uint64
	listeners []func(Change)

	pixMu   sync.Mutex
	pix     map[string]*pixelState // the computed pixel walls, by blinded conversation id
	members map[string]*members    // by blinded conversation id; loaded on first use
	// upgraded notes the conversations already checked for views of an older build
	upgraded map[string]bool
	healed   map[string]bool // conversations looked at for copies an older build kept (heal)
	mended   sync.Map        // blinded conversation id -> looked over for damaged records (mend)
	// dueAt is, by blinded conversation id, when the first event kept back for its date may count (Meta.FutureDue):
	// a read looks here, so it costs nothing while nothing waits
	dueAt sync.Map
	// eraseAt is, by blinded conversation id, when the first body held after a deletion goes (Meta.EraseDue); 0: none.
	eraseAt sync.Map
	rev     uint64
	wants   *ratelimit.Keyed[types.PeerID] // Wants answered per peer (see wantRate)
}

type rulesBox struct{ r GroupRules }

// New returns the log of the account with identity key selfPub; sign signs with it.
func New(st storage.Storage, selfPub []byte, sign func([]byte) ([]byte, error)) *Log {
	var pub types.PeerPublicKey
	copy(pub[:], selfPub)
	self := types.PeerPubKeyToID(pub)
	return &Log{st: st, self: self, selfHex: peerHex(self), selfPub: append([]byte(nil), selfPub...),
		sign: sign, now: time.Now, members: map[string]*members{}, healed: map[string]bool{},
		wants: ratelimit.NewKeyed[types.PeerID](wantRate, wantBurst, 4096)}
}

// Self is this account's peer id.
func (l *Log) Self() types.PeerID { return l.self }

// SetGroupRules tells the log about groups: their founders, roles and present state.
func (l *Log) SetGroupRules(r GroupRules) { l.rules.Store(rulesBox{r}) }

func (l *Log) groupRules() GroupRules {
	if b, ok := l.rules.Load().(rulesBox); ok {
		return b.r
	}
	return nil
}

// OnChange registers f to hear about every applied event.
func (l *Log) OnChange(f func(Change)) {
	l.mu.Lock()
	l.listeners = append(l.listeners, f)
	l.mu.Unlock()
}

// membersOf is the membership history of a group's log. Call with l.mu held.
func (l *Log) membersOf(bc string) *members {
	if m, ok := l.members[bc]; ok {
		return m
	}
	m := &members{links: map[chainHash]link{}}
	m.load = func(author types.PeerID, h chainHash) (link, bool) {
		k := linkKey(bc, h.id())
		if !l.st.Exists(k) {
			return link{}, false
		}
		raw, err := l.st.Get(k)
		if err != nil || len(raw) < 2*hashLen || !bytes.Equal(raw[:hashLen], h[:]) ||
			string(raw[2*hashLen:]) != l.ba(peerHex(author)) {
			return link{}, false
		}
		out := link{hash: h, author: author}
		copy(out.prev[:], raw[hashLen:])
		return out, true
	}
	if entries, err := l.st.FindValues(memberPrefix(bc), 0); err == nil {
		for _, en := range entries {
			e, id, err := Decode(en.Value)
			if err != nil || e.Kind != KindMember {
				continue
			}
			if b, ok := decodeMember(e); ok {
				m.add(newMemberEv(e, id, b))
			}
		}
	}
	if entries, err := l.st.FindValues(devicePrefix(bc), 0); err == nil {
		for _, en := range entries {
			if e, _, err := Decode(en.Value); err == nil && e.Kind == KindDevices {
				if r, err := readRecord(e); err == nil {
					m.addRecord(r)
				}
			}
		}
	}
	l.members[bc] = m
	return m
}

// rightsAt is what author may do at point p of c. Call with l.mu held.
func (l *Log) rightsAt(c Conv, bc string, author types.PeerID, pub []byte, p pos) Rights {
	switch c.Kind {
	case KindDM:
		if author == l.self || author == c.Peer {
			return DMRights
		}
	case KindGroup:
		rules := l.groupRules()
		if rules == nil {
			return Rights{}
		}
		m := l.membersOf(bc)
		st, ok := m.stateAt(rules, c, p)
		if !ok {
			return rules.Current(c, author)
		}
		if r, in := st.roles[author]; in {
			return rightsOf(r)
		}
		if p != atEnd && len(pub) == authorLen {
			if r, later := m.admittedLater(rules, c, author, pub, p); later {
				return rightsOf(r)
			}
		}
	}
	return Rights{}
}

// atEnd is a point after every event.
var atEnd = pos{L: ^uint64(0)}

// RightsOf is what peer may do in c now.
func (l *Log) RightsOf(c Conv, peer types.PeerID) Rights {
	l.mu.Lock()
	defer l.mu.Unlock()
	bc := l.bc(c.ID)
	r := l.rightsAt(c, bc, peer, nil, atEnd)
	if c.Kind == KindGroup && r.Member && l.timeoutLocked(c, bc, peer) > 0 {
		r = muted(r)
	}
	return r
}

// Participant reports whether peer takes part in c now.
func (l *Log) Participant(c Conv, peer types.PeerID) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rightsAt(c, l.bc(c.ID), peer, nil, atEnd).Member
}

// known reports whether author's events in c are kept even when not allowed: a participant of a
// direct chat, or anyone a member vouched for in a group's membership history (see vouchedFor).
// Call with l.mu held.
func (l *Log) known(c Conv, bc string, e *Event) bool {
	author := AuthorID(e)
	switch c.Kind {
	case KindDM:
		return author == l.self || author == c.Peer
	case KindGroup:
		if l.rightsAt(c, bc, author, nil, atEnd).Member {
			return true
		}
		// a member the group service knows whose admission has not reached the log yet: keep its
		// event, the admission brings it in (a rebuild)
		if rules := l.groupRules(); rules != nil {
			if rules.Current(c, author).Member {
				return true
			}
			if f, ok := rules.Founder(c); ok && f == author {
				return true // the founder's events: the roster that starts the group may come later
			}
		}
		return l.vouchedFor(c, bc, author, e.Author)
	}
	return false
}

// vouchedFor reports whether the group's membership history names author through somebody who
// may (a member now, one the group service knows, or the founder): an event of such a member that
// adds, admits or removes author, or author's own join with an invitation such a member made. A
// stranger's own membership event vouches for nobody: kept, it made every later event of that key
// "known", stored and synced to the whole group. Call with l.mu held.
func (l *Log) vouchedFor(c Conv, bc string, author types.PeerID, pub []byte) bool {
	rules := l.groupRules()
	memo := map[types.PeerID]bool{}
	may := func(by types.PeerID) bool {
		if by == author {
			return false
		}
		if v, ok := memo[by]; ok {
			return v
		}
		v := l.rightsAt(c, bc, by, nil, atEnd).Member
		if !v && rules != nil {
			f, ok := rules.Founder(c)
			v = rules.Current(c, by).Member || ok && f == by
		}
		memo[by] = v
		return v
	}
	return l.membersOf(bc).mentions(author, pub, may)
}

func (l *Log) notify(ch *Change) {
	if ch == nil {
		return
	}
	if ch.Pixels {
		l.pixelDrop(l.bc(ch.Conv.ID)) // the wall is computed again at the next look
	}
	l.mu.Lock()
	ls := append(([]func(Change))(nil), l.listeners...)
	l.mu.Unlock()
	if ch.Rev == 0 {
		ch.Rev = l.nextRev()
	}
	for _, f := range ls {
		f(*ch)
	}
}

func (l *Log) saveMeta(bc string, m *Meta) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return l.st.Set(metaKey(bc), raw)
}

func (l *Log) loadMeta(bc string, c Conv) *Meta {
	k := metaKey(bc)
	if l.st.Exists(k) {
		if raw, err := l.st.Get(k); err == nil {
			var m Meta
			if json.Unmarshal(raw, &m) == nil {
				m.init()
				return &m
			}
		}
	}
	return newMeta(c)
}

// Open makes sure the conversation exists (so it shows in the list before its first message).
func (l *Log) Open(c Conv) error {
	l.mend(c)
	l.mu.Lock()
	defer l.mu.Unlock()
	bc := l.bc(c.ID)
	if l.st.Exists(metaKey(bc)) {
		return nil
	}
	raw, err := json.Marshal(newMeta(c))
	if err != nil {
		return err
	}
	if e, ok := l.whoEntry(c, bc); ok {
		if err := l.st.Set(e.Key, e.Value); err != nil {
			return err
		}
	}
	return l.st.Set(metaKey(bc), raw)
}

// txn gathers the writes of one event so they land together.
type txn struct {
	woken   []byte // where the event applied as modeWoken is stored
	l       *Log
	c       Conv
	bc      string
	meta    *Meta
	head    []storage.Entry // the event itself: written first
	sets    []storage.Entry
	dels    [][]byte
	views   map[string]*View
	order   []string
	changed map[string]bool
	synced  bool // the event came by sync: history, not news
	members []MemberChange
	writing bool // the event is one this account writes, not one that came from the others
	pixel   bool // a pixel wall record was applied
	avatar  bool // a pose record was applied
	info    bool // the name, the description or the picture of the group changed
	look    bool // the look of the group changed
}

func (l *Log) newTxn(c Conv, bc string, meta *Meta) *txn {
	return &txn{l: l, c: c, bc: bc, meta: meta, views: map[string]*View{}, changed: map[string]bool{}}
}

func (t *txn) put(k, v []byte) { t.sets = append(t.sets, storage.Entry{Key: k, Value: v}) }
func (t *txn) del(k []byte)    { t.dels = append(t.dels, k) }
func (t *txn) touch(id string) { t.changed[id] = true }

func (t *txn) view(id string) *View {
	if v, ok := t.views[id]; ok {
		return v
	}
	v := &View{ID: id}
	k := viewKey(t.bc, id)
	if t.l.st.Exists(k) {
		if raw, err := t.l.st.Get(k); err == nil {
			_ = json.Unmarshal(raw, v)
			v.ID = id
		}
	}
	t.views[id] = v
	t.order = append(t.order, id)
	return v
}

func (t *txn) commit(marker []byte, id string) error {
	sets := append([]storage.Entry(nil), t.head...)
	sets = append(sets, t.sets...)
	for _, id := range t.order {
		raw, err := json.Marshal(t.views[id])
		if err != nil {
			return err
		}
		sets = append(sets, storage.Entry{Key: viewKey(t.bc, id), Value: raw})
	}
	if marker != nil {
		sets = append(sets, storage.Entry{Key: indexKey(t.bc, id), Value: marker})
	}
	meta, err := json.Marshal(t.meta)
	if err != nil {
		return err
	}
	sets = append(sets, storage.Entry{Key: metaKey(t.bc), Value: meta})
	if e, ok := t.l.whoEntry(t.c, t.bc); ok {
		sets = append(sets, e)
	}
	return storage.WriteBatch(t.l.st, sets, t.dels)
}

func (t *txn) change() *Change {
	ch := &Change{Conv: t.c, Meta: *t.meta, Rev: t.l.nextRev(), Members: t.members, Pixels: t.pixel, Avatars: t.avatar, Info: t.info, Look: t.look}
	ids := make([]string, 0, len(t.changed))
	for id := range t.changed {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if v := t.views[id]; v != nil && v.Present {
			ch.Messages = append(ch.Messages, v.Render(t.meta.Conv, t.l.selfHex))
		}
	}
	return ch
}

type indexEntry struct {
	A string `json:"a"`
	S uint64 `json:"s"`
	F bool   `json:"f,omitempty"` // stored as a fork
	R bool   `json:"r,omitempty"` // kept but not allowed: no effects
}

func hexRef(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return hex.EncodeToString(b)
}

// strip rewrites a stored event without its body.
func (t *txn) strip(k []byte) {
	if !t.l.st.Exists(k) {
		return
	}
	raw, err := t.l.st.Get(k)
	if err != nil {
		return
	}
	var e Event
	if proto.Unmarshal(raw, &e) != nil || Stripped(&e) || e.Kind == KindDevices {
		return
	}
	if out, err := Encode(Strip(&e)); err == nil {
		t.put(k, out)
	}
}

func (t *txn) stripEdits(v *View) {
	for _, r := range v.EditRefs { // views written before the edits were thinned out
		t.strip(eventKey(t.bc, t.l.ba(r.A), r.S))
	}
	for k, r := range v.Edits {
		t.strip(eventKey(t.bc, t.l.ba(r.A+r.N), r.S)) // every author's newest: the older ones are tombstones already
		r.Text = ""
		v.Edits[k] = r
	}
	for k, r := range v.Aside { // and the newest of every other lane
		if asideKind(k) == KindEdit {
			t.strip(eventKey(t.bc, t.l.ba(r.A+r.N), r.S))
		}
	}
}

// supersede keeps one body per (writer, subject): a register that replaces the writer's earlier one takes the body of
// that event away (a tombstone: header and body hash stay, so the chain and the signature still check); one that loses
// to it is stored as a tombstone itself. Another lane of the same author replaces nothing here, whatever the view
// shows: its register is set aside (View.Aside). The verdict is not touched, only what is stored.
// slot is the author's register on the subject (had: there is one), r the new one, which the caller then applies.
func (t *txn) supersede(v *View, kind uint32, emoji string, slot Reg, had bool, r Reg, e *Event, store *[]byte) {
	writer := r.A + r.N
	if cur, ok := v.newestOf(writer, kind, emoji, slot, had); ok {
		if !r.after(cur) {
			if !Stripped(e) {
				if out, err := Encode(Strip(e)); err == nil {
					*store = out
				}
			}
			return
		}
		t.strip(eventKey(t.bc, t.l.ba(writer), cur.S))
	}
	if !had || r.after(slot) { // r takes the slot
		delete(v.Aside, asideKey(writer, kind, emoji))
		if had && slot.A+slot.N != writer {
			v.setAside(kind, emoji, slot)
		}
		return
	}
	v.setAside(kind, emoji, r)
}

// applyMode says how an event reaches apply.
type applyMode int

const (
	modeNew        applyMode = iota // a new event: stored with its effects
	modeReplay                      // a stored event, applied again by a rebuild
	modeReplayFork                  // a stored event of an equivocating author, applied again
	modeWoken                       // a stored event that waited for its message (txn.woken is where it is stored)
)

// apply applies one verified event: its effects on the views, and the bookkeeping of the version
// vector. raw is its encoding (what is stored for it unless the event's content has to go).
func (l *Log) apply(t *txn, e *Event, id EventID, raw []byte, own bool, mode applyMode) error {
	if (e.Kind == KindGroupMeta || e.Kind == KindMemberProfile || e.Kind == KindGroupLook) && Stripped(e) && mode == modeNew {
		return errStrippedMeta // not kept: the version vector does not move, and the sync asks again
	}
	authorID := AuthorID(e)
	author := peerHex(authorID)
	idHex := id.String()
	at := pos{e.Lamport, idHex}
	if !own && e.Lamport > t.meta.MaxLamport+maxLamportJump {
		return ErrClock
	}
	// The date of an event is its author's word. One dated ahead of this clock by more than the skew waits: it counts
	// for nothing until its date is near, and a replay finds it again. A membership event is weighed by its place in
	// the chains, and a pixel by the rule of its own wall (pixelwall.md: a date ahead of the members is refused once they
	// have written after it), so neither is held back here.
	if !own && mode != modeReplayFork && e.Kind != KindMember && e.Kind != KindPixel && e.TsMs > l.now().UnixMilli()+maxFutureSkewMs {
		return ErrFuture
	}
	store := raw

	if t.c.Kind == KindGroup {
		if cl := l.closeOf(t.bc); cl != nil && !(e.Kind == KindClose && cl.ID == idHex) && !cl.allows(e.Author, e.Lane, e.Seq) {
			return ErrClosed // a closed group takes only what the owner had seen when closing it
		}
	}

	if mode == modeNew && t.c.Kind == KindGroup {
		// before it is weighed: a cut's past may go on through it
		l.membersOf(t.bc).note(link{hash: hashOf(e), prev: prevOfEvent(e), author: authorID})
	}

	var err error
	if e.Kind == KindDevices {
		err = l.applyDevices(t, e, idHex, raw, mode)
	} else if !own && (t.c.Kind == KindGroup || e.Kind == KindThread) && waitsForTarget(e) && !t.view(hexRef(e.Target)).Present &&
		l.rightsAt(t.c, t.bc, authorID, e.Author, at).Member {
		// it cannot be weighed without the channel of what it acts on: kept without effect until the target
		// comes (wake)
		if mode == modeNew && t.meta.Waiting[author] >= MaxWaitingPerAuthor {
			return fmt.Errorf("%w: operations waiting for their message", ErrQuota)
		}
		if t.meta.Waiting == nil {
			t.meta.Waiting = map[string]uint32{}
		}
		t.meta.Waiting[author]++ // a rebuild counts them again, without those whose message came
		t.put(parkKey(t.bc, hexRef(e.Target), idHex), []byte(idHex))
	} else if e.Kind == KindMember {
		err = l.applyMember(t, e, at, raw, mode)
	} else {
		rights := l.rightsAt(t.c, t.bc, authorID, e.Author, at)
		if !rights.Member {
			return ErrNotParticipant
		}
		if t.c.Kind == KindGroup && !own {
			if rules := l.groupRules(); rules != nil && l.membersOf(t.bc).cutOff(rules, t.c, authorID, signedAt{hashOf(e), prevOfEvent(e)}, at, e.Kind,
				eventNeed(e, t.ownsTarget(e, author))) {
				return ErrNotParticipant // written after their removal, placed before it
			}
		}
		if t.c.Kind == KindGroup && !own && l.membersOf(t.bc).deviceCut(authorID, hashOf(e), markOf(e)) {
			return ErrNotParticipant // written by a device its account removed
		}
		if t.c.Kind == KindGroup && timedOutKind(e.Kind) {
			if rules := l.groupRules(); rules != nil && l.membersOf(t.bc).timedOut(rules, t.c, authorID, e.Lane, e.Seq, e.TsMs) {
				return ErrForbidden // written during their timeout
			}
		}
		if t.c.Kind == KindGroup && e.Kind != KindChannel && e.Kind != KindProfile && e.Kind != KindGroupMeta && e.Kind != KindMemberProfile && e.Kind != KindGroupLook {
			// what the author may do in the channel the event acts in
			if ch, ok := t.channel(t.eventChannel(e)); ok && len(ch.Overrides) > 0 {
				if role, _, ok := l.memberAt(t.c, t.bc, authorID, e.Author, at); ok {
					in := PermRights(ch.PermsIn(role))
					in.Manage, in.Invite, in.Roles, in.MentionAll, in.Info = rights.Manage, rights.Invite, rights.Roles, rights.MentionAll, rights.Info
					rights = in
				}
			}
		}
		switch e.Kind {
		case KindMsg:
			if len(e.Thread) == 0 && !rights.Send || len(e.Thread) > 0 && !rights.Threads {
				return ErrForbidden // a comment in a thread takes the right to comment, not to post
			}
			if t.c.Kind == KindGroup {
				if st, ok := t.channel(channelOf(e)); ok && (st.Category || len(e.Thread) == 0 && st.ReadOnly && !rights.Manage) {
					return ErrForbidden // an announcements channel: only managers post (others comment)
				}
			}
			if !msgAllowed(e, rights) {
				return ErrForbidden
			}
			if !rights.MentionAll && namesEverybody(e) {
				return ErrForbidden // @all takes its own right, checked here like the others
			}
			err = t.applyMsg(e, idHex, author, rights.Info, &store)
		case KindEdit:
			if !editAllowed(e, rights) {
				return ErrForbidden
			}
			err = t.applyEdit(e, author, &store)
		case KindDelete:
			err = t.applyDelete(e, author, rights)
		case KindReact:
			if !rights.React {
				return ErrForbidden
			}
			err = t.applyReact(e, author, &store)
		case KindPollVote:
			if !rights.Send {
				return ErrForbidden
			}
			err = t.applyPollVote(e, author, &store)
		case KindPollClose:
			if !rights.Send {
				return ErrForbidden
			}
			err = t.applyPollClose(e, author)
		case KindPin:
			if !rights.Pin {
				return ErrForbidden
			}
			err = t.applyPin(e, author)
		case KindChannel:
			var actor *Role
			role, st, ok := l.memberAt(t.c, t.bc, authorID, e.Author, at)
			if ok {
				actor = &role
			}
			err = t.applyChannel(e, author, rights, actor, st)
		case KindClose:
			err = l.applyClose(t, e, idHex, at)
		case KindPixel:
			err = l.applyPixel(t, e, idHex, rights, own, mode)
		case KindAvatar:
			err = t.applyAvatar(e, author)
		case KindThread:
			err = t.applyThread(e, author, rights)
		case KindProfile:
			err = t.applyProfile(e, author, rights)
		case KindSound:
			err = t.applySound(e, author, rights)
		case KindMemberProfile:
			err = t.applyMemberProfile(e, idHex, author, rights)
		case KindGroupMeta:
			err = t.applyGroupMeta(e, idHex, author, rights)
		case KindGroupLook:
			err = t.applyGroupLook(e, idHex, author, rights)
		case KindReach:
			// infrastructure: every member writes it, whatever it may post
			err = l.applyReach(t, e, author, own, mode, &store)
		case KindMemberKeys:
			err = l.applyMemberKeys(t, e, author, own, mode, &store)
		default:
			// a kind this build cannot read is held to what a message is: it takes the right to
			// write (and no timeout, see above), and an announcements channel is for managers
			if !rights.Send {
				return ErrForbidden
			}
			if t.c.Kind == KindGroup {
				if st, ok := t.channel(channelOf(e)); ok && (st.Category || st.ReadOnly && !rights.Manage) {
					return ErrForbidden
				}
			}
			if mode == modeNew && !own { // what others send; the author's own log is theirs to fill
				if t.meta.Unknown[author] >= MaxUnknownPerAuthor {
					return ErrQuota // not kept: a rejected copy would take the room all the same
				}
				if t.meta.Unknown == nil {
					t.meta.Unknown = map[string]uint32{}
				}
				t.meta.Unknown[author]++
			}
		}
	}
	if err != nil {
		return err
	}
	l.keep(t, e, idHex, raw, store, mode)
	if e.Lamport > t.meta.MaxLamport {
		t.meta.MaxLamport = e.Lamport
	}
	return nil
}

// waitsForTarget: the event acts on a message and is weighed in that message's channel. A tombstone says
// nothing and does not wait.
func waitsForTarget(e *Event) bool {
	if len(e.Target) == 0 {
		return false
	}
	switch e.Kind {
	case KindDelete, KindPin, KindThread, KindPollClose:
		return true
	case KindEdit, KindReact, KindPollVote:
		return !Stripped(e)
	}
	return false
}

func parkPrefix(bc, target string) []byte { return bs(pfxPark + bc + "/" + target + "/") }

func parkKey(bc, target, id string) []byte { return append(parkPrefix(bc, target), id...) }

func (t *txn) ownsTarget(e *Event, author string) bool {
	if len(e.Target) == 0 {
		return false
	}
	v := t.view(hexRef(e.Target))
	return v.Present && v.Author == author
}

// markFork notes that author signed two different events under seq.
func (m *Meta) markFork(author string, seq uint64) {
	if m.Forks == nil {
		m.Forks = map[string]uint64{}
	}
	m.Forks[author] = seq
}

// markChainFork notes that author signed two events after one, the later one numbered seq.
func (m *Meta) markChainFork(author string, seq uint64) {
	if m.ChainForks == nil {
		m.ChainForks = map[string]uint64{}
	}
	m.ChainForks[author] = seq
}

// ChainForked reports whether peer was seen signing two events after one in c.
func (l *Log) ChainForked(c Conv, peer types.PeerID) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	meta := l.loadMeta(l.bc(c.ID), c)
	for _, w := range meta.writers(peer) {
		if meta.ChainForks[w] != 0 {
			return true
		}
	}
	return false
}

// keep stores an event (new) or its rewritten form (replay) and advances the version vector.
func (l *Log) keep(t *txn, e *Event, idHex string, raw, store []byte, mode applyMode) {
	author := writerOf(e)
	ba := l.ba(author)
	ekey := eventKey(t.bc, ba, e.Seq)
	if mode == modeWoken { // counted when it came
		if !bytes.Equal(store, raw) {
			t.put(t.woken, store)
		}
		return
	}
	l.noteTips(t, e, author)
	links, forked := l.storeLink(t.bc, e)
	t.head = append(t.head, links...)
	if forked {
		t.meta.markFork(author, e.Seq)
		t.meta.markChainFork(author, e.Seq)
		if mode == modeNew {
			warnFork(t.meta.Conv, author, e.Seq)
		}
	}
	if AuthorID(e) == l.self {
		// ours: written here, on another device, or handed back by a peer after a restore. A copy that
		// has written since it was made goes on with its own chain: the older events the others hand
		// back do not take its head (they would cut the new chain off the admission).
		if own := t.meta.own(hex.EncodeToString(e.Lane)); e.Seq > own.OwnSeq {
			h := hashOf(e)
			own.OwnSeq = e.Seq
			if t.writing || !own.OwnLocal || hex.EncodeToString(e.Prev) == own.OwnHead {
				own.OwnHead = hex.EncodeToString(h[:])
			}
			if t.writing {
				own.OwnLocal = true
			}
		}
	}
	switch mode {
	case modeReplay:
		t.meta.Kept++
		if !bytes.Equal(store, raw) {
			t.put(ekey, store)
		}
	case modeReplayFork:
		if !bytes.Equal(store, raw) {
			t.put(forkKey(t.bc, idHex), store)
		}
		t.meta.markFork(author, e.Seq) // the meta of a rebuild starts empty
		return
	default:
		if l.st.Exists(ekey) {
			// a second event under one (author, seq): an equivocating author
			t.head = append(t.head, storage.Entry{Key: forkKey(t.bc, idHex), Value: store})
			t.meta.markFork(author, e.Seq)
			return
		}
		t.head = append(t.head, storage.Entry{Key: ekey, Value: store})
		t.meta.Kept++
	}
	if e.Seq > t.meta.Max[author] {
		t.meta.Max[author] = e.Seq
	}
	if e.Seq == t.meta.VV[author]+1 {
		n := e.Seq
		for l.st.Exists(eventKey(t.bc, ba, n+1)) {
			n++
		}
		t.meta.VV[author] = n
	}
}

// applyMember takes a membership event: it joins the group's membership history whether or not it
// is allowed (a membership event that comes later but sits earlier in the log may allow it).
func (l *Log) applyMember(t *txn, e *Event, at pos, raw []byte, mode applyMode) error {
	if t.c.Kind != KindGroup {
		return ErrForbidden
	}
	b, ok := decodeMember(e)
	if !ok {
		return ErrBadBody
	}
	m := l.membersOf(t.bc)
	if mode == modeNew {
		t.put(memberKey(t.bc, e.Lamport, at.ID), raw)
		m.add(newMemberEv(e, idOf(e), b))
	}
	rules := l.groupRules()
	if rules == nil || !m.allowed(rules, t.c, at) {
		return ErrForbidden
	}
	if mode == modeNew {
		t.members = append(t.members, MemberChange{Author: AuthorID(e), Member: append([]byte(nil), b.Member...), Action: b.Action, TS: e.TsMs})
	}
	if mode == modeNew && (e.Lamport <= t.meta.MaxLamport || e.Lamport <= t.meta.HeldLamport) {
		// it changes who could do what at points already applied or held
		t.meta.Rebuild = true
	}
	if b.Action == MemberDefine && mode == modeNew {
		for _, k := range m.cutsNow(rules, t.c) {
			if k.at == at && t.meta.Max[peerHex(k.target)] > 0 && l.anyCutAway(t.c, t.bc, k.target) {
				t.meta.Rebuild = true
				break
			}
		}
	}
	if target, ok := pubToID(b.Member); ok && mode == modeNew {
		switch b.Action {
		case MemberRemove, MemberBan, MemberRole:
			// a removal or a demotion takes away what its actor had not seen, wherever it sits: if
			// something of that is applied already, weigh it again
			if t.meta.maxOf(target) > 0 && l.anyCutAway(t.c, t.bc, target) {
				t.meta.Rebuild = true
			}
		case MemberTimeout:
			// as does a timeout with what its target signed after the last event it names (none named: a member
			// who had written nothing the actor saw), lane by lane
			for _, w := range t.meta.writers(target) {
				_, lane := splitWriter(w)
				if t.meta.Max[w] > uptoOf(b, lane) {
					t.meta.Rebuild = true
				}
			}
		}
	}
	return nil
}

// rejectable reports whether an event refused with err is still kept: it was well formed and
// signed by somebody who takes part, it just may not do this (yet). Kept, it fills its author's
// sequence (so the version vector moves on and sync stops offering it) and a rebuild weighs it
// again after a membership change.
func rejectable(err error) bool {
	return err == ErrForbidden || err == ErrBadBody || err == ErrClock || err == ErrFuture || err == ErrNotParticipant || err == ErrClosed
}

// keepRejected stores an event that was not allowed, without effects.
func (l *Log) keepRejected(t *txn, e *Event, id EventID, raw []byte) {
	t.views, t.order, t.changed = map[string]*View{}, nil, map[string]bool{}
	t.sets, t.dels, t.head = nil, nil, nil
	if e.Kind == KindMember && t.c.Kind == KindGroup {
		if b, ok := decodeMember(e); ok {
			t.put(memberKey(t.bc, e.Lamport, id.String()), raw)
			l.membersOf(t.bc).add(newMemberEv(e, id, b))
		}
	}
	if e.Kind == KindPixel {
		// a refused record fills the author's budget too: refusing is not free for the log
		if t.meta.Pixels == nil {
			t.meta.Pixels = map[string]uint32{}
		}
		t.meta.Pixels[peerHex(AuthorID(e))]++
	}
	l.keep(t, e, id.String(), raw, raw, modeNew)
}

// applyMsg applies a message. canInfo is the author's right to publish the group's look: only with it does the
// service mark of an attachment count (a message of anyone else is an ordinary one, so nobody can hide a message).
func (t *txn) applyMsg(e *Event, idHex, author string, canInfo bool, store *[]byte) error {
	var body MsgBody
	stripped := Stripped(e)
	if !stripped {
		if err := proto.Unmarshal(e.Body, &body); err != nil || !validText(body.Text) || len(body.Metadata) > MaxTextLen || !validMentions(&body) {
			return ErrBadBody
		}
		if body.Poll != nil && (!validPoll(body.Poll) || body.Att != nil) {
			return ErrBadBody
		}
		if body.Att != nil && (t.c.Kind != KindGroup || checkAttachment(body.Att) != nil) {
			return ErrBadBody // a file travels as an attachment in a group only; a direct chat offers it over files/2
		}
	}
	v := t.view(idHex)
	v.Present = true
	v.Author, v.Seq, v.Lamport, v.TS = author, e.Seq, e.Lamport, e.TsMs
	v.Lane = hex.EncodeToString(e.Lane)
	v.Type, v.Text, v.Metadata = body.Type, body.Text, body.Metadata
	v.Att, v.Poll = nil, nil
	if !stripped {
		if validPoll(body.Poll) {
			v.Poll = body.Poll
		}
		v.Silent = body.Silent && body.Att != nil && canInfo && t.c.Kind == KindGroup && len(e.Thread) == 0
	}
	quiet := v.Silent // a stripped copy keeps what the full one said
	if a := body.Att; a != nil {
		v.Att = &AttView{Fid: hex.EncodeToString(a.Fid), Size: a.Size, Root: hex.EncodeToString(a.MerkleRoot), Name: a.Name, Mime: a.Mime}
	}
	v.Mentions, v.MentionsAll = nil, body.All
	for _, m := range body.Mentions {
		v.Mentions = append(v.Mentions, hex.EncodeToString(m))
	}
	v.ReplyTo, v.Thread = hexRef(e.ReplyTo), hexRef(e.Thread)
	v.Channel = channelOf(e)
	v.Stripped = stripped
	del, _ := v.deleted()
	if del {
		if fid := v.fileID(); fid != "" {
			v.GoneFile = fid
		}
		erase := t.erasable(idHex, v)
		if !stripped && erase {
			if out, err := Encode(Strip(e)); err == nil {
				*store = out
			}
			v.Stripped = true
		}
		v.Text, v.Metadata, v.Att, v.Poll = "", "", nil, nil
		if erase {
			t.stripEdits(v)
		}
	} else if stripped {
		v.Withheld = true
	}
	if v.Att != nil {
		t.put(attKey(t.bc, v.Att.Fid, idHex), []byte(idHex)) // the file is found by its id (AttachmentIn)
	}
	if v.Thread == "" && v.Channel != "" {
		// a message in one of a group's channels: that channel's history and reader; the
		// conversation's last message is the newest of all its channels
		t.put(chanOrderKey(t.bc, v.Channel, e.Lamport, idHex), []byte(idHex))
		st := t.meta.chan_(v.Channel)
		if quiet {
			// a service message is in the history but is not the last message and is not unread
		} else if e.Lamport >= st.LastLamport {
			st.LastLamport, st.LastID, st.LastTS = e.Lamport, idHex, e.TsMs
		}
		if !quiet && e.Lamport >= t.meta.LastLamport {
			t.meta.LastLamport, t.meta.LastID, t.meta.LastTS = e.Lamport, idHex, e.TsMs
		}
		if quiet {
			// nothing to count
		} else if author == t.l.selfHex {
			if e.Lamport > st.ReadLamport {
				st.ReadLamport, st.Unread, st.Mentions, st.ThreadMentions = e.Lamport, 0, 0, nil
			}
		} else if !t.synced || e.Lamport > st.ReadLamport {
			st.Unread++
			if v.names(t.l.selfHex) {
				st.Mentions++
			}
		}
	} else if v.Thread == "" {
		t.put(orderKey(t.bc, e.Lamport, idHex), []byte(idHex))
		if !quiet && e.Lamport >= t.meta.LastLamport {
			t.meta.LastLamport, t.meta.LastID, t.meta.LastTS = e.Lamport, idHex, e.TsMs
		}
		if quiet {
			// nothing to count
		} else if author == t.l.selfHex {
			if e.Lamport > t.meta.ReadLamport {
				t.meta.ReadLamport, t.meta.Unread, t.meta.Mentions, t.meta.ThreadMentions = e.Lamport, 0, 0, nil
			}
		} else if !t.synced || e.Lamport > t.meta.ReadLamport {
			// new to me whatever its clock: one written without having seen my last message sorts
			// before it, below the read point, and is still unread (MarkRead counts again). Old
			// history that came by sync is not news.
			t.meta.Unread++
			if v.names(t.l.selfHex) {
				t.meta.Mentions++
			}
		}
	} else {
		t.put(threadKey(t.bc, v.Thread, e.Lamport, idHex), []byte(idHex))
		root := t.view(v.Thread)
		root.Replies++
		if e.TsMs > root.LastReplyTS {
			root.LastReplyTS = e.TsMs
		}
		if v.names(t.l.selfHex) {
			// a thread has no unread count, so a mention in it is counted on its own
			if v.Channel != "" {
				if st := t.meta.chan_(v.Channel); !t.synced || e.Lamport > st.ReadLamport {
					st.Mentions++
					st.ThreadMentions = pushMention(st.ThreadMentions, e.Lamport)
				}
			} else if !t.synced || e.Lamport > t.meta.ReadLamport {
				t.meta.Mentions++
				t.meta.ThreadMentions = pushMention(t.meta.ThreadMentions, e.Lamport)
			}
		}
		t.touch(v.Thread)
	}
	if v.Pin != nil && v.Pin.On && !del {
		t.put(pinKey(t.bc, idHex), []byte(idHex))
	}
	t.touch(idHex)
	return nil
}

func (t *txn) applyEdit(e *Event, author string, store *[]byte) error {
	var body EditBody
	if !Stripped(e) {
		if err := proto.Unmarshal(e.Body, &body); err != nil || !validText(body.Text) {
			return ErrBadBody
		}
	}
	target := hexRef(e.Target)
	v := t.view(target)
	if v.Present && v.Author != author {
		return ErrForbidden
	}
	if Stripped(e) {
		t.noteBare(e, author)
		return nil // it says nothing: an edit of a deleted message, or one whose full copy is to come
	}
	cur, had := v.Edits[author]
	nr := Reg{L: e.Lamport, A: author, N: hex.EncodeToString(e.Lane), S: e.Seq, TS: e.TsMs, Text: body.Text}
	t.supersede(v, KindEdit, "", cur, had, nr, e, store)
	t.confirmBare(e)
	v.applyEdit(nr, evRef{A: writerOf(e), S: e.Seq})
	if del, _ := v.deleted(); del {
		if !Stripped(e) && t.erasable(target, v) {
			if out, err := Encode(Strip(e)); err == nil {
				*store = out
			}
		}
		for k, r := range v.Edits {
			r.Text = ""
			v.Edits[k] = r
		}
	}
	t.touch(target)
	return nil
}

func (t *txn) applyDelete(e *Event, author string, rights Rights) error {
	target := hexRef(e.Target)
	v := t.view(target)
	mod := false
	if v.Present {
		if v.Author != author {
			if !rights.Moderate {
				return ErrForbidden
			}
			mod = true
		}
	} else if rights.Moderate {
		mod = true
	}
	v.applyDelete(Reg{L: e.Lamport, A: author, N: hex.EncodeToString(e.Lane), S: e.Seq, TS: e.TsMs, Mod: mod})
	t.dropBare(author, target)
	if del, _ := v.deleted(); del {
		t.confirmDeleted(target)
	}
	if del, _ := v.deleted(); del && v.Present && !v.Stripped {
		v.GoneFile = v.fileID() // before the body goes: the app removes the copy it received (SEC-REST-1)
		v.Withheld = false
		v.Text, v.Metadata = "", ""
		if t.erasable(target, v) {
			t.strip(eventKey(t.bc, t.l.ba(v.Author+v.Lane), v.Seq))
			v.Stripped = true
			t.stripEdits(v)
		}
		if v.Pin != nil && v.Pin.On {
			t.del(pinKey(t.bc, target))
		}
	}
	t.touch(target)
	return nil
}

func (t *txn) applyReact(e *Event, author string, store *[]byte) error {
	if Stripped(e) {
		t.noteBare(e, author)
		return nil // a tombstone of a reaction its author has replaced
	}
	var body ReactBody
	if err := proto.Unmarshal(e.Body, &body); err != nil || !validEmoji(body.Emoji) {
		return ErrBadBody
	}
	target := hexRef(e.Target)
	v := t.view(target)
	if _, ok := v.Reacts[body.Emoji]; !ok && len(v.Reacts) >= maxEmojiPerMessage {
		return ErrForbidden
	}
	nr := Reg{L: e.Lamport, A: author, N: hex.EncodeToString(e.Lane), S: e.Seq, TS: e.TsMs, On: body.On}
	cur, had := v.Reacts[body.Emoji][author]
	t.supersede(v, KindReact, body.Emoji, cur, had, nr, e, store)
	t.confirmBare(e)
	v.applyReact(body.Emoji, nr)
	t.touch(target)
	return nil
}

func (t *txn) applyPin(e *Event, author string) error {
	var body PinBody
	if err := proto.Unmarshal(e.Body, &body); err != nil {
		return ErrBadBody
	}
	target := hexRef(e.Target)
	v := t.view(target)
	if v.applyPin(Reg{L: e.Lamport, A: author, N: hex.EncodeToString(e.Lane), S: e.Seq, TS: e.TsMs, On: body.On}) {
		del, _ := v.deleted()
		if v.Pin.On && v.Present && !del {
			t.put(pinKey(t.bc, target), []byte(target))
		} else {
			t.del(pinKey(t.bc, target))
		}
	}
	t.touch(target)
	return nil
}

// Ingest applies an event that came from the network. It reports false for one already held.
// An event the author may not write (yet) is kept without effects and reported with its error.
func (l *Log) Ingest(c Conv, raw []byte) (EventID, bool, error) {
	return l.ingest(c, raw, true)
}

// IngestHistory is Ingest for an event of a catch-up: history rather than news, as one of a sync.
func (l *Log) IngestHistory(c Conv, raw []byte) (EventID, bool, error) {
	id, fresh, err := l.ingest(c, raw, false)
	l.RebuildIfNeeded(c)
	return id, fresh, err
}

// ingest applies one event; live is false for one that came by sync, which is history rather than
// news (it counts as unread only above the reader's point), and whose membership changes are
// rebuilt once at the end of the sync page instead of after every event.
func (l *Log) ingest(c Conv, raw []byte, live bool) (EventID, bool, error) {
	e, id, err := Decode(raw)
	if err != nil {
		return EventID{}, false, err
	}
	if !bytes.Equal(e.Conv, c.ID[:]) {
		return id, false, ErrConvMismatch
	}
	if Stripped(e) && !strippable(e.Kind) {
		return id, false, ErrStripped
	}
	l.heal(c)
	l.mu.Lock()
	bc := l.bc(c.ID)
	if l.st.Exists(indexKey(bc, id.String())) {
		ch := l.upgradeWithheld(c, bc, e, id, raw)
		l.mu.Unlock()
		l.notify(ch)
		return id, false, nil
	}
	t := l.newTxn(c, bc, l.loadMeta(bc, c))
	t.synced = !live
	if aerr := l.apply(t, e, id, raw, false, modeNew); aerr != nil {
		if !rejectable(aerr) || !l.known(c, bc, e) {
			// not kept: nor in the membership history held in memory (apply may have put it
			// there, or marked its number)
			l.forget(t, e, pos{e.Lamport, id.String()})
			l.release(bc)
			l.mu.Unlock()
			return id, false, aerr
		}
		t = l.newTxn(c, bc, l.loadMeta(bc, c))
		l.keepRejected(t, e, id, raw)
		if aerr != ErrClock && aerr != ErrFuture && e.Lamport > t.meta.HeldLamport {
			t.meta.HeldLamport = e.Lamport
		}
		if aerr == ErrFuture {
			t.meta.holdUntil(e.TsMs)
			l.dueAt.Store(bc, t.meta.FutureDue)
		}
		err = t.commit(l.marker(e, true), id.String())
		l.release(bc)
		var rch *Change
		if err == nil {
			rch = l.fillGap(c, bc, e, live)
		}
		l.mu.Unlock()
		l.notify(rch)
		if err != nil {
			return id, false, fmt.Errorf("%w: %w", ErrStore, err)
		}
		return id, false, aerr
	}
	if err = t.commit(l.marker(e, false), id.String()); err != nil {
		// not written: the membership history held in memory must not have it either
		l.forget(t, e, pos{e.Lamport, id.String()})
		err = fmt.Errorf("%w: %w", ErrStore, err)
	}
	l.release(bc)
	var ch *Change
	if err == nil {
		ch = t.change()
		if l.completes(c, bc, e) {
			t.meta.Rebuild = true
			l.markRebuild(c, bc)
		}
		if e.Kind == KindMsg {
			l.wake(c, bc, id.String(), ch)
		}
		if live && t.meta.Rebuild {
			if rc, rerr := l.rebuildLocked(c, bc); rerr == nil {
				rc.Members = ch.Members // what this event did to the members is still news
				ch = rc
			}
		}
	}
	l.mu.Unlock()
	l.notify(ch)
	return id, err == nil, err
}

// wake applies the operations that waited for the message id, which is stored now, in log order, and brings
// ch (what the message's arrival changed) up to date. Only they are weighed: the conversation is not computed
// again. Call with l.mu held.
func (l *Log) wake(c Conv, bc, id string, ch *Change) {
	waiting, err := l.st.FindValues(parkPrefix(bc, id), 0)
	if err != nil || len(waiting) == 0 {
		return
	}
	type op struct {
		storedEvent
		key, mark []byte
	}
	var ops []op
	for _, w := range waiting {
		o := op{mark: w.Key}
		raw, err := l.st.Get(indexKey(bc, string(w.Value)))
		var ie indexEntry
		if err != nil || json.Unmarshal(raw, &ie) != nil {
			continue
		}
		for _, k := range [][]byte{eventKey(bc, l.ba(ie.A), ie.S), forkKey(bc, string(w.Value))} {
			if !l.st.Exists(k) {
				continue
			}
			if raw, err := l.st.Get(k); err == nil {
				if e, eid, err := Decode(raw); err == nil && eid.String() == string(w.Value) {
					o.storedEvent, o.key = storedEvent{e: e, id: eid, raw: raw}, k
					break
				}
			}
		}
		if o.e != nil {
			ops = append(ops, o)
		}
	}
	sort.Slice(ops, func(i, j int) bool {
		return pos{ops[i].e.Lamport, ops[i].id.String()}.less(pos{ops[j].e.Lamport, ops[j].id.String()})
	})
	t := l.newTxn(c, bc, l.loadMeta(bc, c))
	for _, o := range ops {
		t.woken = o.key
		err := l.apply(t, o.e, o.id, o.raw, false, modeWoken)
		if err != nil {
			slog.Debug("convlog: an operation on a message does not count", "conv", c.ID.String()[:8],
				"kind", o.e.Kind, "event", o.id.String(), "reason", err)
			t.meta.HeldLamport = max(t.meta.HeldLamport, o.e.Lamport)
		}
		if a := peerHex(AuthorID(o.e)); t.meta.Waiting[a] > 0 {
			t.meta.Waiting[a]--
		}
		t.put(indexKey(bc, o.id.String()), l.marker(o.e, err != nil))
		t.del(o.mark)
	}
	if t.commit(nil, "") != nil {
		l.markRebuild(c, bc) // not written: computed again later
		return
	}
	t.touch(id)
	now := t.change()
	seen := map[string]bool{}
	for _, m := range now.Messages {
		seen[m.ID] = true
	}
	for _, m := range ch.Messages {
		if !seen[m.ID] {
			now.Messages = append(now.Messages, m)
		}
	}
	ch.Messages, ch.Meta, ch.Rev = now.Messages, now.Meta, now.Rev
}

// release takes back the note of the event being applied (see members.note). Call with l.mu held.
func (l *Log) release(bc string) {
	if m, ok := l.members[bc]; ok {
		m.release()
	}
}

// markRebuild notes that the conversation is to be computed again.
func (l *Log) markRebuild(c Conv, bc string) {
	meta := l.loadMeta(bc, c)
	meta.Rebuild = true
	if raw, err := json.Marshal(meta); err == nil {
		_ = l.st.Set(metaKey(bc), raw)
	}
}

// fillGap computes the conversation again (at the end of the sync page for history) when the event
// just stored without effect closes a gap in a chain a cut looks along.
func (l *Log) fillGap(c Conv, bc string, e *Event, live bool) *Change {
	if !l.completes(c, bc, e) {
		return nil
	}
	l.markRebuild(c, bc)
	if !live {
		return nil
	}
	ch, _ := l.rebuildLocked(c, bc)
	return ch
}

// Accepted reports whether the log holds the event and gave it effect (not kept as refused).
func (l *Log) Accepted(c Conv, id EventID) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := indexKey(l.bc(c.ID), id.String())
	if !l.st.Exists(k) {
		return false
	}
	raw, err := l.st.Get(k)
	if err != nil {
		return false
	}
	var ie indexEntry
	return json.Unmarshal(raw, &ie) == nil && !ie.R
}

func (l *Log) marker(e *Event, rejected bool) []byte {
	raw, _ := json.Marshal(indexEntry{A: writerOf(e), S: e.Seq, R: rejected})
	return raw
}

// upgradeWithheld takes the full copy of a message or an edit whose bodyless copy is stored, unless
// the message has been deleted since: it takes the stored one's place and the conversation is
// computed again, so it is weighed exactly as if it had come first.
func (l *Log) upgradeWithheld(c Conv, bc string, e *Event, id EventID, raw []byte) *Change {
	if (e.Kind == KindReach || e.Kind == KindMemberKeys) && !Stripped(e) && len(e.Body) != 0 {
		return l.upgradeRecord(c, bc, e, raw)
	}
	if (e.Kind != KindMsg && e.Kind != KindEdit && e.Kind != KindPollVote && e.Kind != KindReact) || Stripped(e) {
		return nil
	}
	key, ok := l.strippedAt(bc, e, id)
	if !ok {
		return nil
	}
	target := id.String()
	if e.Kind != KindMsg {
		target = hexRef(e.Target)
	}
	meta := l.loadMeta(bc, c)
	if del, _ := l.newTxn(c, bc, meta).view(target).deleted(); del {
		return nil
	}
	// set before the copy is replaced: a stop in between computes the conversation again later
	meta.Rebuild = true
	state, err := json.Marshal(meta)
	if err != nil || l.st.Set(metaKey(bc), state) != nil || l.st.Set(key, raw) != nil {
		return nil
	}
	ch, err := l.rebuildLocked(c, bc)
	if err != nil {
		return nil
	}
	return ch
}

// strippedAt is where the bodyless copy of the event id is stored: under its author's number, or
// beside it as the second event under that number.
func (l *Log) strippedAt(bc string, e *Event, id EventID) ([]byte, bool) {
	for _, key := range [][]byte{eventKey(bc, l.ba(writerOf(e)), e.Seq), forkKey(bc, id.String())} {
		if !l.st.Exists(key) {
			continue
		}
		raw, err := l.st.Get(key)
		if err != nil {
			continue
		}
		var old Event
		if proto.Unmarshal(raw, &old) == nil && Stripped(&old) && idOf(&old) == id {
			return key, true
		}
	}
	return nil, false
}

// Draft is an event this account is about to write.
type Draft struct {
	Kind    uint32
	Target  EventID
	ReplyTo EventID
	Thread  EventID
	Body    []byte
	Ext     []byte
	// TsMs is the event's time when the writer has committed to it already (a group's start); 0: now.
	TsMs int64
}

// Append writes an event of this account and returns its encoded form, to send to the others.
func (l *Log) Append(c Conv, d Draft) ([]byte, EventID, error) {
	return l.append(c, d, false)
}

// AppendKept is Append for an event that may not be allowed yet (a membership change that waits for
// what allows it to arrive): such an event is kept without effects and returned to be sent.
func (l *Log) AppendKept(c Conv, d Draft) ([]byte, EventID, error) {
	return l.append(c, d, true)
}

// HasRoster reports whether a group's log holds its founder's roster (its membership is on the
// log).
func (l *Log) HasRoster(c Conv) bool {
	rules := l.groupRules()
	if c.Kind != KindGroup || rules == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _, ok := l.membersOf(l.bc(c.ID)).walk(rules, c, nil)
	return ok
}

// AuthorSeq is the highest sequence number of author's events this log has: what a timeout of
// them records as the last before it (MemberBody.upto_seq).
func (l *Log) AuthorSeq(c Conv, author types.PeerID) uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.loadMeta(l.bc(c.ID), c).maxOf(author)
}

// Roles are the roles a group's log defines now: its custom ones and the built-in ones it changed.
func (l *Log) Roles(c Conv) []Role {
	rules := l.groupRules()
	if c.Kind != KindGroup || rules == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	st, _, ok := l.membersOf(l.bc(c.ID)).walk(rules, c, nil)
	if !ok {
		return nil
	}
	out := make([]Role, 0, len(st.defs))
	for _, r := range st.defs {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Rank != out[j].Rank {
			return out[i].Rank > out[j].Rank
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// AppendRole defines a role of a group (d.Removed: a custom one goes).
func (l *Log) AppendRole(c Conv, d *RoleDef) ([]byte, EventID, error) {
	if c.Kind != KindGroup {
		return nil, EventID{}, ErrForbidden
	}
	body, err := proto.Marshal(&MemberBody{Action: MemberDefine, Def: d})
	if err != nil {
		return nil, EventID{}, err
	}
	if _, ok := decodeMember(&Event{Kind: KindMember, Body: body}); !ok {
		return nil, EventID{}, ErrBadBody
	}
	// weighed first: a refused membership event would stay in the history kept in memory
	rules := l.groupRules()
	if rules == nil {
		return nil, EventID{}, ErrForbidden
	}
	l.mu.Lock()
	st, _, ok := l.membersOf(l.bc(c.ID)).walk(rules, c, nil)
	allowed := ok && st.clone().define(rules, c, l.self, d)
	l.mu.Unlock()
	if !allowed {
		return nil, EventID{}, ErrForbidden
	}
	return l.Append(c, Draft{Kind: KindMember, Body: body})
}

func (l *Log) append(c Conv, d Draft, keepRefused bool) ([]byte, EventID, error) {
	if g := l.guard.Load(); g != nil {
		if err := (*g)(); err != nil {
			return nil, EventID{}, err // nothing is written, so the author's sequence has no gap
		}
	}
	l.mu.Lock()
	bc := l.bc(c.ID)
	meta := l.loadMeta(bc, c)
	lane := l.writeLane()
	seq := max(meta.own(hex.EncodeToString(lane)).OwnSeq, meta.Max[writerName(l.self, lane)]) + 1
	e := &Event{Conv: c.ID[:], Author: l.selfPub, Lane: lane, Seq: seq, Lamport: meta.MaxLamport + 1,
		TsMs: l.now().UnixMilli(), Kind: d.Kind, Body: d.Body, Ext: d.Ext}
	if d.TsMs != 0 {
		e.TsMs = d.TsMs
	}
	if c.Kind == KindGroup && d.Kind == KindMember {
		body, err := l.withSeen(c, bc, d.Body)
		if err != nil {
			l.mu.Unlock()
			return nil, EventID{}, err
		}
		e.Body = l.withLanes(meta, body)
	}
	if c.Kind == KindGroup && d.Kind == KindDevices {
		body, err := l.withHeads(c, bc, d.Body)
		if err != nil {
			l.mu.Unlock()
			return nil, EventID{}, err
		}
		e.Body = body
	}
	e.Prev = l.nextPrev(c, bc, meta, lane)
	if !d.Target.IsZero() {
		e.Target = d.Target[:]
	}
	if !d.ReplyTo.IsZero() {
		e.ReplyTo = d.ReplyTo[:]
	}
	if !d.Thread.IsZero() {
		e.Thread = d.Thread[:]
	}
	if err := l.signByDevice(e); err != nil {
		l.mu.Unlock()
		return nil, EventID{}, err
	}
	if err := Sign(e, l.sign); err != nil {
		l.mu.Unlock()
		return nil, EventID{}, err
	}
	raw, err := Encode(e)
	if err != nil {
		l.mu.Unlock()
		return nil, EventID{}, err
	}
	id := idOf(e)
	if !l.writable(c, raw) {
		l.mu.Unlock()
		l.oversized(c, raw, "an event fits no message, it is not written")
		return nil, EventID{}, ErrTooBig
	}
	t := l.newTxn(c, bc, meta)
	t.writing = true
	if err := l.apply(t, e, id, raw, true, modeNew); err != nil {
		if !keepRefused || !rejectable(err) {
			// not kept: nor in the membership history held in memory (apply may have put it
			// there), or a later change would give it effect here and nowhere else
			l.forget(t, e, pos{e.Lamport, id.String()})
			if err == ErrForbidden && c.Kind == KindGroup && timedOutKind(d.Kind) {
				if until := l.timeoutLocked(c, bc, l.self); until != 0 {
					err = &TimeoutError{Until: until}
				}
			}
			l.release(bc)
			l.mu.Unlock()
			return nil, id, err
		}
		t = l.newTxn(c, bc, l.loadMeta(bc, c))
		t.writing = true
		l.keepRejected(t, e, id, raw)
		if e.Lamport > t.meta.MaxLamport {
			t.meta.MaxLamport = e.Lamport // our clock moves on, so our next event comes after it
		}
		err = t.commit(l.marker(e, true), id.String())
		l.release(bc)
		l.mu.Unlock()
		if err != nil {
			return nil, id, err
		}
		return raw, id, nil
	}
	err = t.commit(l.marker(e, false), id.String())
	l.release(bc)
	var ch *Change
	if err == nil {
		ch = t.change()
		if t.meta.Rebuild {
			if rc, rerr := l.rebuildLocked(c, bc); rerr == nil {
				rc.Members = ch.Members // what this event did to the members is still news
				ch = rc
			}
		}
	}
	l.mu.Unlock()
	l.notify(ch)
	if err != nil {
		return nil, id, err
	}
	return raw, id, nil
}

func encodeBody(m proto.Message) []byte {
	b, _ := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	return b
}

// AppendMessage writes a message. replyTo and thread may be zero.
func (l *Log) AppendMessage(c Conv, text string, typ uint32, metadata string, replyTo, thread EventID) ([]byte, EventID, error) {
	if !validText(text) || len(metadata) > MaxTextLen {
		return nil, EventID{}, ErrBadBody
	}
	return l.Append(c, Draft{Kind: KindMsg, ReplyTo: replyTo, Thread: thread,
		Body: encodeBody(&MsgBody{Text: text, Type: typ, Metadata: metadata})})
}

// AppendEdit replaces the text of one of my messages.
func (l *Log) AppendEdit(c Conv, target EventID, text string) ([]byte, EventID, error) {
	if !validText(text) {
		return nil, EventID{}, ErrBadBody
	}
	return l.Append(c, Draft{Kind: KindEdit, Target: target, Body: encodeBody(&EditBody{Text: text})})
}

// AppendDelete deletes a message for everyone.
func (l *Log) AppendDelete(c Conv, target EventID) ([]byte, EventID, error) {
	return l.Append(c, Draft{Kind: KindDelete, Target: target})
}

// AppendReact sets or clears my reaction on a message.
func (l *Log) AppendReact(c Conv, target EventID, emoji string, on bool) ([]byte, EventID, error) {
	if !validEmoji(emoji) {
		return nil, EventID{}, ErrBadBody
	}
	return l.Append(c, Draft{Kind: KindReact, Target: target, Body: encodeBody(&ReactBody{Emoji: emoji, On: on})})
}

// AppendPin pins or unpins a message for the conversation.
func (l *Log) AppendPin(c Conv, target EventID, on bool) ([]byte, EventID, error) {
	return l.Append(c, Draft{Kind: KindPin, Target: target, Body: encodeBody(&PinBody{On: on})})
}

func (l *Log) render(bc, conv string, id string) (Message, bool) {
	k := viewKey(bc, id)
	if !l.st.Exists(k) {
		return Message{}, false
	}
	raw, err := l.st.Get(k)
	if err != nil {
		return Message{}, false
	}
	var v View
	if json.Unmarshal(raw, &v) != nil || !v.Present {
		return Message{}, false
	}
	v.ID = id
	return v.Render(conv, l.selfHex), true
}

// DeletedFile names the file (its ID, hex) a deleted message carried; false for a message that stands, one without
// a file and an unknown one. A deleted message shows no file, but the device that received it still holds a copy:
// the app removes it by this (SEC-REST-1).
func (l *Log) DeletedFile(c Conv, id string) (string, bool) {
	l.views.RLock()
	defer l.views.RUnlock()
	raw, err := l.st.Get(viewKey(l.bc(c.ID), id))
	if err != nil {
		return "", false
	}
	var v View
	if json.Unmarshal(raw, &v) != nil || !v.Present {
		return "", false
	}
	if del, _ := v.deleted(); !del {
		return "", false
	}
	if v.GoneFile != "" {
		return v.GoneFile, true
	}
	fid := v.fileID()
	return fid, fid != ""
}

// page reads one page of an index whose values are message ids.
func (l *Log) page(bc, conv string, prefix []byte, cursor string, limit int) ([]Message, string, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	start := prefix
	if cursor != "" {
		b, err := hex.DecodeString(cursor)
		if err != nil || !bytes.HasPrefix(b, prefix) {
			return nil, "", errors.New("bad cursor")
		}
		start = b
	}
	entries, err := l.st.FindValuesSeek(prefix, start, limit+1)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(entries) > limit {
		next = hex.EncodeToString(entries[limit].Key)
		entries = entries[:limit]
	}
	out := make([]Message, 0, len(entries))
	for _, e := range entries {
		if m, ok := l.render(bc, conv, string(e.Value)); ok {
			out = append(out, m)
		}
	}
	return out, next, nil
}

// pageOf is page under the lock of the views. A damaged record met on the way is put right and the page read again.
func (l *Log) pageOf(c Conv, prefix []byte, cursor string, limit int) ([]Message, string, error) {
	read := func() ([]Message, string, error) {
		l.views.RLock()
		defer l.views.RUnlock()
		return l.page(l.bc(c.ID), c.ID.String(), prefix, cursor, limit)
	}
	seen := l.damageSeen()
	msgs, next, err := read()
	if l.damageSeen() != seen {
		l.mend(c)
		msgs, next, err = read()
	}
	return msgs, next, err
}

// History returns a page of a conversation, newest message first; pass the returned cursor to
// get the page before it ("" when there is none). Thread messages are not in it (see Thread).
func (l *Log) History(c Conv, cursor string, limit int) ([]Message, string, error) {
	l.releaseDue(c)
	return l.pageOf(c, orderPrefix(l.bc(c.ID)), cursor, limit)
}

// Thread returns a page of the thread under root, oldest first.
func (l *Log) Thread(c Conv, root EventID, cursor string, limit int) ([]Message, string, error) {
	l.releaseDue(c)
	return l.pageOf(c, threadPrefix(l.bc(c.ID), root.String()), cursor, limit)
}

// Pins returns the pinned messages, most recently pinned first.
func (l *Log) Pins(c Conv) ([]Message, error) {
	l.views.RLock()
	defer l.views.RUnlock()
	bc := l.bc(c.ID)
	entries, err := l.st.FindValues(pinPrefix(bc), 0)
	if err != nil {
		return nil, err
	}
	out := make([]Message, 0, len(entries))
	for _, e := range entries {
		if m, ok := l.render(bc, c.ID.String(), string(e.Value)); ok && m.Pinned {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PinnedAt > out[j].PinnedAt })
	return out, nil
}

// Message returns one message.
func (l *Log) Message(c Conv, id EventID) (Message, bool) {
	l.releaseDue(c)
	l.views.RLock()
	defer l.views.RUnlock()
	bc := l.bc(c.ID)
	return l.render(bc, c.ID.String(), id.String())
}

// Meta returns the state of a conversation.
func (l *Log) Meta(c Conv) (Meta, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	bc := l.bc(c.ID)
	if !l.st.Exists(metaKey(bc)) {
		return Meta{}, false
	}
	return *l.loadMeta(bc, c), true
}

// Conversations lists every conversation, most recently active first.
func (l *Log) Conversations() ([]Meta, error) {
	entries, err := l.st.FindValues([]byte(pfxMeta), 0)
	if err != nil {
		return nil, err
	}
	if st, ok := l.st.(storage.Salvager); ok {
		// the read above has met any damaged one
		if unclean, seen := st.Damage(); unclean || seen > 0 {
			l.mendList()
			if entries, err = l.st.FindValues([]byte(pfxMeta), 0); err != nil {
				return nil, err
			}
		}
	}
	out := make([]Meta, 0, len(entries))
	for _, e := range entries {
		var m Meta
		if json.Unmarshal(e.Value, &m) == nil {
			out = append(out, m)
			l.noteWho(m)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].LastTS != out[j].LastTS {
			return out[i].LastTS > out[j].LastTS
		}
		return out[i].Conv < out[j].Conv
	})
	return out, nil
}

// MarkRead records that the reader has seen the conversation up to message upTo.
func (l *Log) MarkRead(c Conv, upTo EventID) error {
	l.mu.Lock()
	bc := l.bc(c.ID)
	meta := l.loadMeta(bc, c)
	t := l.newTxn(c, bc, meta)
	v := t.view(upTo.String())
	if !v.Present {
		l.mu.Unlock()
		return ErrNotFound
	}
	if v.Lamport > meta.ReadLamport {
		meta.ReadLamport = v.Lamport
	}
	// everything above the read point in the main history is unread (my own messages move the
	// read point themselves)
	entries, err := l.st.FindValuesSeek(orderPrefix(bc), orderPrefix(bc), 10000)
	if err != nil {
		l.mu.Unlock()
		return err
	}
	n, named := 0, 0
	p := len(orderPrefix(bc))
	for _, e := range entries {
		if len(e.Key) < p+8 {
			continue
		}
		lam := ^binary.BigEndian.Uint64(e.Key[p : p+8])
		if lam <= meta.ReadLamport {
			break
		}
		if m, ok := l.render(bc, meta.Conv, string(e.Value)); ok {
			if m.Silent {
				continue
			}
			n++
			if m.Mentioned {
				named++
			}
		} else {
			n++
		}
	}
	inThreads, kept := aboveRead(meta.ThreadMentions, meta.ReadLamport)
	meta.Unread, meta.Mentions, meta.ThreadMentions = n, named+inThreads, kept
	t.views = map[string]*View{} // nothing about the message changed
	t.order = nil
	err = t.commit(nil, "")
	ch := &Change{Conv: c, Meta: *meta, Rev: l.nextRev()}
	l.mu.Unlock()
	if err == nil {
		l.notify(ch)
	}
	return err
}

// Drop forgets a conversation: every event and view of it this log keeps (we left a group, or it
// was deleted). Nothing is sent; a peer that syncs with us no longer finds it shared.
func (l *Log) Drop(c Conv) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	bc := l.bc(c.ID)
	for _, p := range []string{pfxEvent, pfxFork, pfxIndex, pfxOrder, pfxView, pfxThread, pfxPin, pfxMember, pfxChan, pfxChanO, pfxAtt, pfxPixel, pfxAva, pfxReach, pfxKEM, pfxLink, pfxTip, pfxNext, pfxMemProf, pfxHold, pfxDevice, pfxPark, pfxQuarantine} {
		entries, err := l.st.FindValues(bs(p+bc+"/"), 0)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := l.st.Delete(e.Key); err != nil {
				return err
			}
		}
	}
	_ = l.st.Delete(soundKey(bc))
	_ = l.st.Delete(whoKey(bc))
	_ = l.st.Delete(groupMetaKey(bc))
	_ = l.st.Delete(groupLookKey(bc))
	delete(l.upgraded, bc)
	delete(l.members, bc)
	l.pixelDrop(bc)
	if l.st.Exists(closeKey(bc)) {
		if err := l.st.Delete(closeKey(bc)); err != nil { // a forgotten group is not still closed if it comes back
			return err
		}
	}
	if l.st.Exists(metaKey(bc)) {
		return l.st.Delete(metaKey(bc))
	}
	return nil
}

// Export is what a group's log holds, for a snapshot a newcomer imports (a .fogzip): the
// membership history first (it decides what the rest may do), then every author's events, up to
// maxBytes in all. Each event is signed by its author, so whoever passes the snapshot on cannot
// change one; an importer takes them as it takes events from a member.
func (l *Log) Export(c Conv, maxBytes int) [][]byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	bc := l.bc(c.ID)
	var out [][]byte
	size := 0
	seen := map[string]bool{}
	add := func(raw []byte) bool {
		raw = l.shareable(bc, raw)
		if size+len(raw) > maxBytes {
			return false
		}
		k := string(raw)
		if !seen[k] {
			seen[k] = true
			out = append(out, raw)
			size += len(raw)
		}
		return true
	}
	if entries, err := l.st.FindValues(memberPrefix(bc), 0); err == nil {
		for _, e := range entries {
			if !add(e.Value) {
				return out
			}
		}
	}
	if entries, err := l.st.FindValues(bs(pfxEvent+bc+"/"), 0); err == nil {
		for _, e := range entries {
			if !add(e.Value) {
				return out
			}
		}
	}
	return out
}

// ImportHistory takes events that came from outside a sync (a snapshot file) as history: each is
// verified and weighed as one a member sends, none counts as news. It returns how many were new.
func (l *Log) ImportHistory(c Conv, raws [][]byte) int {
	n, _ := l.importHistory(c, raws)
	return n
}

// TakeHistory is ImportHistory for a sender that can be asked again: it reports an event that could not be written
// (ErrStore). An event the log refuses is no error.
func (l *Log) TakeHistory(c Conv, raws [][]byte) error {
	_, err := l.importHistory(c, raws)
	return err
}

func (l *Log) importHistory(c Conv, raws [][]byte) (n int, failed error) {
	for _, raw := range raws {
		if isReach(raw) {
			continue // a record never comes from a file
		}
		switch _, fresh, err := l.ingest(c, raw, false); {
		case errors.Is(err, ErrStore):
			failed = err
		case err == nil && fresh:
			n++
		}
	}
	l.RebuildIfNeeded(c)
	return n, failed
}

// Kept is how many events of a conversation this log holds, a second event under one number apart. The state
// of the conversation tells it; only one an older build wrote is counted, once.
func (l *Log) Kept(c Conv) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	bc := l.bc(c.ID)
	if !l.st.Exists(metaKey(bc)) {
		return 0
	}
	m := l.loadMeta(bc, c)
	if m.Counted {
		return m.Kept
	}
	entries, err := l.st.FindValues(bs(pfxEvent+bc+"/"), 0)
	if err != nil {
		return m.Kept
	}
	m.Kept, m.Counted = len(entries), true
	_ = l.saveMeta(bc, m) // not kept: counted again next time
	return m.Kept
}

// releaseDue applies the events that were kept back for their date once the date is near (a read finds them due).
func (l *Log) releaseDue(c Conv) {
	l.mend(c)
	l.eraseDue(c)
	v, ok := l.dueAt.Load(l.bc(c.ID))
	if !ok || l.now().UnixMilli() < v.(int64) {
		return
	}
	l.RebuildIfNeeded(c)
}
