package convlog

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"maps"
	"slices"
	"sort"

	"github.com/echofog/echofog-core/internal/storage"
	"github.com/echofog/echofog-core/pkg/api/types"
	"google.golang.org/protobuf/proto"
)

// Every author's events of a conversation form a chain: each names the full hash of the one before
// it (Event.prev, signed and outside the body). A removal names the heads of its target's chains
// (MemberBody.seen), so what the remover saw is told apart from whatever the removed one signs
// afterwards, wherever they place it and however they number it.

// maxSeen bounds the heads a removal names: one for every lane an author can have.
const maxSeen = maxLane + 1

// link is one step of a chain: what the event with full hash names as the one before it.
type link struct {
	hash, prev chainHash // prev is zero for the first
	author     types.PeerID
}

func prevOfEvent(e *Event) chainHash {
	var h chainHash
	if len(e.Prev) == hashLen {
		copy(h[:], e.Prev)
	}
	return h
}

// linkRec is how a link is stored: the full hash, the previous one, the blinded author.
func linkRec(h, prev chainHash, ba string) []byte { return key(h[:], prev[:], bs(ba)) }

// storeLink keeps the event's link and notes its place after the one it names. It reports whether
// another event already names the same one.
func (l *Log) storeLink(bc string, e *Event) (sets []storage.Entry, forked bool) {
	h, prev := hashOf(e), prevOfEvent(e)
	author := l.ba(peerHex(AuthorID(e)))
	sets = []storage.Entry{{Key: linkKey(bc, h.id()), Value: linkRec(h, prev, author)}}
	if prev == (chainHash{}) {
		return sets, false
	}
	if len(e.Lane) != 0 {
		// two lanes may name one event: a fork is two of one writer; followed looks at this mark too
		sets = append(sets, storage.Entry{Key: nextKey(bc, author+laneMark, prev), Value: h[:]})
	}
	k := nextKey(bc, l.ba(writerOf(e)), prev)
	if l.st.Exists(k) {
		raw, err := l.st.Get(k)
		return sets, err == nil && !bytes.Equal(raw, h[:])
	}
	return append(sets, storage.Entry{Key: k, Value: h[:]}), false
}

// holds reports whether the event with full hash h is stored.
func (l *Log) holds(bc string, h chainHash) bool {
	k := linkKey(bc, h.id())
	if !l.st.Exists(k) {
		return false
	}
	raw, err := l.st.Get(k)
	return err == nil && len(raw) >= hashLen && bytes.Equal(raw[:hashLen], h[:])
}

// eventByHash is the stored event with full hash h, and whether it sits beside another one under
// its number.
func (l *Log) eventByHash(bc string, h chainHash) (raw []byte, e *Event, fork bool) {
	if !l.holds(bc, h) {
		return nil, nil, false
	}
	k := indexKey(bc, h.id().String())
	marker, err := l.st.Get(k)
	var ie indexEntry
	if err != nil || json.Unmarshal(marker, &ie) != nil {
		return nil, nil, false
	}
	for i, key := range [][]byte{eventKey(bc, l.ba(ie.A), ie.S), forkKey(bc, h.id().String())} {
		if !l.st.Exists(key) {
			continue
		}
		got, err := l.st.Get(key)
		if err != nil {
			continue
		}
		x := &Event{}
		if proto.Unmarshal(got, x) == nil && hashOf(x) == h {
			return got, x, i == 1
		}
	}
	return nil, nil, false
}

// followed reports whether some stored event of author names h as the one before it.
func (l *Log) followed(bc string, author types.PeerID, h chainHash) bool {
	ba := l.ba(peerHex(author))
	return l.st.Exists(nextKey(bc, ba, h)) || l.st.Exists(nextKey(bc, ba+laneMark, h))
}

// laneMark sets apart what the lanes of an author name from what lane 0 does.
const laneMark = "+"

// followedBy is followed for the events of one writer.
func (l *Log) followedBy(bc, writer string, h chainHash) bool {
	return l.st.Exists(nextKey(bc, l.ba(writer), h))
}

// prevOf is the link of author's event with full hash h, among the events held (the one being
// applied included).
func (m *members) prevOf(author types.PeerID, h chainHash) (chainHash, bool) {
	if m.cur != nil && m.cur.hash == h {
		return m.cur.prev, m.cur.author == author
	}
	if k, ok := m.links[h]; ok {
		return k.prev, k.author == author
	}
	if m.load == nil {
		return chainHash{}, false
	}
	k, ok := m.load(author, h)
	if !ok {
		return chainHash{}, false
	}
	m.links[h] = k // a stored link does not change
	return k.prev, true
}

func (m *members) invalidate() {
	m.exclKnown, m.cutList, m.chains = false, nil, nil
	for _, r := range m.records {
		r.past = nil
	}
}

// note tells the history about the event being applied, which is not stored yet. It matters only
// when a cut's past already names it: then the past goes on through it. release takes it back.
func (m *members) note(k link) {
	named := !m.exclKnown
	for _, c := range m.cutList {
		named = named || c.past.has(k.hash)
	}
	for _, r := range m.records {
		named = named || r.past != nil && r.past.has(k.hash)
	}
	if named {
		m.cur = &k
		m.invalidate()
	}
}

func (m *members) release() {
	if m.cur != nil {
		m.cur = nil
		m.invalidate()
	}
}

// heads are the heads of author's chains as this copy holds them: the events that count and that no
// other such event names as the one before it, the highest numbers first, maxSeen at most. Call
// with l.mu held.
func (l *Log) heads(c Conv, bc string, author types.PeerID) ([][]byte, error) {
	type head struct {
		h   chainHash
		seq uint64
	}
	var counted []head
	named := map[chainHash]bool{}
	err := l.eventsOfAuthor(c, bc, author, func(e *Event) bool {
		if !l.cutAway(c, bc, e) {
			counted = append(counted, head{hashOf(e), e.Seq})
			named[prevOfEvent(e)] = true
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(counted, func(i, j int) bool {
		if counted[i].seq != counted[j].seq {
			return counted[i].seq > counted[j].seq
		}
		return bytes.Compare(counted[i].h[:], counted[j].h[:]) < 0
	})
	var out [][]byte
	for _, x := range counted {
		if !named[x.h] && len(out) < maxSeen {
			out = append(out, append([]byte(nil), x.h[:]...))
		}
	}
	return out, nil
}

// eventsOfAuthor calls f for every stored event of author until it returns false. They were
// verified when they were taken, so they are not verified again.
func (l *Log) eventsOfAuthor(c Conv, bc string, author types.PeerID, f func(*Event) bool) error {
	var prefixes [][]byte
	for _, w := range l.loadMeta(bc, c).writers(author) {
		prefixes = append(prefixes, eventPrefix(bc, l.ba(w)))
	}
	prefixes = append(prefixes, forkPrefix(bc))
	for i, prefix := range prefixes {
		entries, err := l.st.FindValues(prefix, 0)
		if err != nil {
			return err
		}
		for _, en := range entries {
			e := &Event{}
			if proto.Unmarshal(en.Value, e) != nil || (i == len(prefixes)-1 && AuthorID(e) != author) {
				continue
			}
			if !f(e) {
				return nil
			}
		}
	}
	return nil
}

// cutAway reports whether a removal, a ban, a demotion or a leaving takes e away.
func (l *Log) cutAway(c Conv, bc string, e *Event) bool {
	rules := l.groupRules()
	if c.Kind != KindGroup || rules == nil {
		return false
	}
	m := l.membersOf(bc)
	at := pos{e.Lamport, idOf(e).String()}
	if e.Kind == KindMember {
		return m.excluded(rules, c)[at]
	}
	return e.Kind != KindDevices && m.deviceCut(AuthorID(e), hashOf(e), markOf(e)) ||
		m.cutOff(rules, c, AuthorID(e), signedAt{hashOf(e), prevOfEvent(e)}, at, e.Kind, l.needOf(bc, e))
}

// anyCutAway reports whether some stored event of author is taken away.
func (l *Log) anyCutAway(c Conv, bc string, author types.PeerID) bool {
	found := false
	err := l.eventsOfAuthor(c, bc, author, func(e *Event) bool {
		found = l.cutAway(c, bc, e)
		return !found
	})
	return found || err != nil
}

// completes reports whether storing e changes what a cut of its author takes from events already
// weighed: e closes a gap, either under an event that names it (which may now reach the admission
// of its author) or between the cut's past and an event refused for lying behind it.
func (l *Log) completes(c Conv, bc string, e *Event) bool {
	rules := l.groupRules()
	if c.Kind != KindGroup || rules == nil {
		return false
	}
	m := l.membersOf(bc)
	author, h := AuthorID(e), hashOf(e)
	cuts := m.cutsNow(rules, c)
	has, inPast := false, false
	for _, k := range cuts {
		if k.target == author {
			has = true
			inPast = inPast || k.past.has(h)
		}
	}
	for _, r := range m.records {
		if r.author == author {
			has = true
			inPast = inPast || m.pastOfRecord(r).has(h)
		}
	}
	if !has || l.cutAway(c, bc, e) {
		return false
	}
	if l.followed(bc, author, h) {
		return true
	}
	prev := prevOfEvent(e)
	return inPast && prev != (chainHash{}) && l.refused(bc, prev.id())
}

// refused reports whether the event id is held without effect.
func (l *Log) refused(bc string, id EventID) bool {
	k := indexKey(bc, id.String())
	if !l.st.Exists(k) {
		return false
	}
	raw, err := l.st.Get(k)
	var ie indexEntry
	return err == nil && json.Unmarshal(raw, &ie) == nil && ie.R
}

// nextPrev is what the next event of this account names: the join that let it in last, while no
// event of its own follows that one, and otherwise the last event it wrote; per lane, the first
// event of a lane naming the account's newest one. Call with l.mu held.
func (l *Log) nextPrev(c Conv, bc string, meta *Meta, lane []byte) []byte {
	if rules := l.groupRules(); c.Kind == KindGroup && rules != nil {
		m := l.membersOf(bc)
		var admission chainHash
		excl := m.excluded(rules, c)
		m.replay(rules, c, excl, m.rosterIndex(rules, c, excl), func(memberEv, *memberState) {}, func(ev memberEv, allowed bool) {
			if target, ok := pubToID(ev.body.Member); ok && allowed && ev.body.Action == MemberJoin && target == l.self && ev.author != l.self {
				admission = ev.hash
			}
		})
		if admission != (chainHash{}) && !l.followedBy(bc, writerName(l.self, lane), admission) {
			return admission[:]
		}
	}
	if b, err := hex.DecodeString(meta.own(hex.EncodeToString(lane)).OwnHead); err == nil && len(b) == hashLen {
		return b
	}
	if len(lane) != 0 {
		return l.latestOwn(bc, meta)
	}
	return nil
}

// withSeen fills in what a removal, a ban or a role change of this account saw of its target.
func (l *Log) withSeen(c Conv, bc string, body []byte) ([]byte, error) {
	var b MemberBody
	if proto.Unmarshal(body, &b) != nil || len(b.Seen) != 0 {
		return body, nil
	}
	if b.Action == MemberDefine && b.Def != nil {
		return l.withHeld(c, bc, &b, body)
	}
	if b.Action != MemberRemove && b.Action != MemberBan && b.Action != MemberRole {
		return body, nil
	}
	target, ok := pubToID(b.Member)
	if !ok {
		return body, nil
	}
	seen, err := l.heads(c, bc, target)
	if err != nil || len(seen) == 0 {
		return body, err
	}
	b.Seen = seen
	return proto.MarshalOptions{Deterministic: true}.Marshal(&b)
}

// maxDefineSeen bounds the events a role definition names: one of each lane of a holder who used what it takes.
const maxDefineSeen = 256

// withHeld fills in, for a role definition that takes rights away, the last event of each lane of a holder that needed
// one of them.
func (l *Log) withHeld(c Conv, bc string, b *MemberBody, body []byte) ([]byte, error) {
	rules := l.groupRules()
	if rules == nil {
		return body, nil
	}
	st, _, ok := l.membersOf(bc).walk(rules, c, nil)
	if !ok {
		return body, nil
	}
	next, ok := st.role(rules, rules.DefaultRole(c))
	if !b.Def.Removed {
		next, ok = Role{Perms: b.Def.Perms, Rank: int(b.Def.Rank)}, true
		if builtin, is := rules.Role(b.Def.Id); is {
			next.Rank = builtin.Rank
		}
	}
	if !ok {
		return body, nil
	}
	// A definition that takes rights names the zero hash first: only one that names something cuts (a build
	// before this one named nothing, and what was done before its definitions stays).
	if cur, ok := st.role(rules, b.Def.Id); !ok || lostBy(cur, next) == 0 {
		return body, nil
	}
	b.Seen = [][]byte{make([]byte, hashLen)}
	for _, id := range st.holders(b.Def.Id) {
		lost := lostBy(st.roles[id], next)
		if lost == 0 || len(b.Seen) >= maxDefineSeen {
			continue
		}
		last := map[string]*Event{} // by lane: each is a chain of its own
		err := l.eventsOfAuthor(c, bc, id, func(e *Event) bool {
			if was := last[string(e.Lane)]; (was == nil || e.Seq > was.Seq) && !l.cutAway(c, bc, e) && l.needOf(bc, e)&lost != 0 {
				last[string(e.Lane)] = e
			}
			return true
		})
		if err != nil {
			return body, err
		}
		for _, lane := range slices.Sorted(maps.Keys(last)) {
			if len(b.Seen) < maxDefineSeen {
				h := hashOf(last[lane])
				b.Seen = append(b.Seen, h[:])
			}
		}
	}
	return proto.MarshalOptions{Deterministic: true}.Marshal(b)
}

// needOf is eventNeed or memberNeed of a stored event.
func (l *Log) needOf(bc string, e *Event) uint32 {
	if e.Kind == KindMember {
		if b, ok := decodeMember(e); ok {
			return memberNeed(AuthorID(e), b)
		}
		return 0
	}
	own := false
	if len(e.Target) > 0 {
		var v View
		if raw, err := l.st.Get(viewKey(bc, hexRef(e.Target))); err == nil && json.Unmarshal(raw, &v) == nil {
			own = v.Present && v.Author == peerHex(AuthorID(e))
		}
	}
	return eventNeed(e, own)
}

// warnFork writes to the node's journal that an author signed two events after one: no client that
// keeps to the protocol does that.
func warnFork(conv string, author string, seq uint64) {
	slog.Warn("convlog: two events of one author name the same previous one", "conv", conv, "author", author, "seq", seq)
}
