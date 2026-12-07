package convlog

import (
	"bytes"
	"encoding/json"
	"sort"

	"github.com/echofog/echofog-core/internal/storage"
	"github.com/echofog/echofog-core/pkg/api/types"
	"google.golang.org/protobuf/proto"
)

// What a removal or a ban takes away, and the copies of events the log does not keep.

// strippable are the kinds whose events may travel without their body: a deleted message, its edits, a vote, a
// reaction or an edit its author has replaced (tombstones), and a reach record a newer one replaced. For every
// other kind the body says what the event does
// (who is banned, which role, what the close lets through): anybody who holds an event can cut its
// body off without breaking the signature, so such a copy is not an event the log may keep. Kept,
// even refused, it would fill its author's number and sync would never bring the full one.
func strippable(kind uint32) bool {
	return kind == KindMsg || kind == KindEdit || kind == KindPollVote || kind == KindReact || kind == KindReach || kind == KindMemberKeys
}

// metaClean marks a conversation whose stored events hold no bodyless copy of another kind.
const metaClean = 1

// heal drops the bodyless copies a build before this one kept, so that sync asks for their numbers
// again and the full events apply.
func (l *Log) heal(c Conv) {
	l.mend(c)
	l.mu.Lock()
	ch := l.healLocked(c, l.bc(c.ID))
	l.mu.Unlock()
	l.notify(ch)
	l.eraseDue(c) // a sync of a conversation nobody reads finds a term past too
}

func (l *Log) healLocked(c Conv, bc string) *Change {
	if l.healed[bc] || !l.st.Exists(metaKey(bc)) || (c.Kind == KindGroup && l.groupRules() == nil) {
		return nil // looked at already, nothing stored, or nothing to weigh it by yet
	}
	meta := l.loadMeta(bc, c)
	if meta.Clean >= metaClean {
		l.healed[bc] = true
		return nil
	}
	save := func() bool {
		raw, err := json.Marshal(meta)
		return err == nil && l.st.Set(metaKey(bc), raw) == nil
	}
	var dels [][]byte
	var closing []byte
	gone := map[string]bool{} // the keys of dropped events
	for _, prefix := range [][]byte{bs(pfxEvent + bc + "/"), forkPrefix(bc)} {
		entries, err := l.st.FindValues(prefix, 0)
		if err != nil {
			return nil // looked at again next time
		}
		for _, en := range entries {
			// verified when it was taken: not again for a whole history
			e := &Event{}
			if proto.Unmarshal(en.Value, e) != nil || !Stripped(e) || strippable(e.Kind) {
				continue
			}
			id := idOf(e)
			gone[string(en.Key)] = true
			dels = append(dels, en.Key, indexKey(bc, id.String()), linkKey(bc, id))
			if p := prevOfEvent(e); p != (chainHash{}) {
				dels = append(dels, nextKey(bc, l.ba(writerOf(e)), p), nextKey(bc, l.ba(peerHex(AuthorID(e)))+laneMark, p))
			}
			if e.Kind == KindMember {
				dels = append(dels, memberKey(bc, e.Lamport, id.String()))
			}
			if cl := l.closeOf(bc); cl != nil && cl.ID == id.String() {
				closing = closeKey(bc)
			}
		}
	}
	if len(dels) == 0 && !meta.Rebuild {
		meta.Clean = metaClean
		l.healed[bc] = save()
		return nil
	}
	if closing != nil {
		dels = append(dels, closing)
	}
	// a second event kept beside a dropped one takes the free place
	var sets []storage.Entry
	if forks, err := l.st.FindValues(forkPrefix(bc), 0); err == nil {
		for _, en := range forks {
			e, _, err := Decode(en.Value)
			if err != nil || gone[string(en.Key)] {
				continue
			}
			k := eventKey(bc, l.ba(writerOf(e)), e.Seq)
			if gone[string(k)] {
				delete(gone, string(k))
				sets = append(sets, storage.Entry{Key: k, Value: en.Value})
				dels = append(dels, en.Key)
			}
		}
	}
	// Rebuild stays set, and Clean unset, until the views are computed again
	meta.Rebuild = true
	if !save() || l.writeChunked(nil, dels) != nil || l.writeChunked(sets, nil) != nil {
		return nil
	}
	delete(l.members, bc)
	ch, err := l.rebuildLocked(c, bc)
	if err != nil {
		return nil
	}
	done := l.loadMeta(bc, c)
	done.Clean = metaClean
	meta = done
	l.healed[bc] = save()
	return ch
}

// cut is an allowed removal, ban, leaving or demotion: what its target signed that the actor had
// not seen does not count.
type cut struct {
	target types.PeerID
	at     pos
	rank   int // the rank of who made it, at that point
	// demotion: a role change that takes rights away. It leaves the target's own content, and what
	// stands after it in the log's order, where the rights of that point decide.
	demotion bool
	// lost: of a role definition, the permissions it took; the cut takes only what needs one of them.
	lost uint32
	past chainSet // the causal past of what the actor saw (members.pastOf)
	// joins are the allowed joins of the target after the cut: the end of one list the cuts of a
	// target share, from the place in it this one takes
	joins []memberRef
	from  int
}

// memberRef is a membership event as a chain names it and as the log orders it.
type memberRef struct {
	hash chainHash
	at   pos
}

// signedAt is an event as its author's chain holds it.
type signedAt struct{ hash, prev chainHash }

// ownContent are the kinds that change nothing but what their author shows.
func ownContent(kind uint32) bool { return kind == KindMsg || kind == KindEdit || kind == KindReact }

// covers reports whether k takes away an event of its target at p. An author picks the clock and
// the number of what they sign, so neither tells whether the remover saw it: its place in the chain
// does. An event counts if it is in the causal past of what the cut names. A member let in again
// starts a chain at the admission, or goes on with theirs through it: what reaches an admission
// that came after the cut, and stands after it, is theirs to sign again.
func (m *members) covers(k *cut, s signedAt, p pos, content bool, need uint32) bool {
	if k.past.has(s.hash) || k.lost != 0 && need&k.lost == 0 {
		return false
	}
	if k.demotion {
		return !content && p.less(k.at)
	}
	for _, j := range k.joins {
		if j.at.less(p) && m.reaches(k.target, s.prev, j.hash) {
			return false
		}
	}
	return true
}

// cuts are the allowed cuts of the history when the events in excl count for nothing.
func (m *members) cuts(rules GroupRules, c Conv, excl map[pos]bool) []*cut {
	return m.cutsFrom(rules, c, excl, m.rosterIndex(rules, c, excl))
}

// cutsFrom is cuts of the history that starts at the roster at ri.
func (m *members) cutsFrom(rules GroupRules, c Conv, excl map[pos]bool, ri int) []*cut {
	var out []*cut
	var state *memberState
	var had Role
	var in bool
	var holders []types.PeerID // of the role being defined
	var held []Role
	rank := 0
	index := map[types.PeerID]*chains{}
	pastOf := func(target types.PeerID, seen []chainHash) chainSet {
		x := index[target]
		if x == nil {
			x = newChains()
			index[target] = x
		}
		return m.pastOf(x, target, seen)
	}
	joins := map[types.PeerID][]memberRef{}
	m.replay(rules, c, excl, ri, func(ev memberEv, before *memberState) {
		state = before
		rank = before.roles[ev.author].Rank
		had, in = Role{}, false
		if target, ok := pubToID(ev.body.Member); ok {
			had, in = before.roles[target]
		}
		holders, held = nil, nil
		if ev.body.Action == MemberDefine && ev.body.Def != nil {
			holders = before.holders(ev.body.Def.Id)
			for _, id := range holders {
				held = append(held, before.roles[id])
			}
		}
	}, func(ev memberEv, allowed bool) {
		if !allowed {
			return
		}
		if ev.body.Action == MemberDefine {
			if len(ev.body.Seen) == 0 {
				return // see withHeld
			}
			seen := seenHashes(ev.body)
			for i, id := range holders {
				if lost := lostBy(held[i], state.roles[id]); lost != 0 {
					out = append(out, &cut{target: id, at: ev.at, rank: rank, demotion: true, lost: lost,
						from: len(joins[id]), past: pastOf(id, seen)})
				}
			}
			return
		}
		target, ok := pubToID(ev.body.Member)
		if !ok {
			return
		}
		switch ev.body.Action {
		case MemberRemove, MemberBan:
			seen := seenHashes(ev.body)
			if ev.author == target {
				seen = append(seen, ev.hash) // a leaving has seen itself and what it follows
			}
			out = append(out, &cut{target: target, at: ev.at, rank: rank, from: len(joins[target]), past: pastOf(target, seen)})
		case MemberRole:
			if now, still := state.roles[target]; in && still && (had.Perms&^now.Perms != 0 || now.Rank < had.Rank) {
				out = append(out, &cut{target: target, at: ev.at, rank: rank, demotion: true, from: len(joins[target]),
					past: pastOf(target, seenHashes(ev.body))})
			}
		case MemberJoin:
			joins[target] = append(joins[target], memberRef{ev.hash, ev.at})
		}
	})
	for _, k := range out {
		k.joins = joins[k.target][k.from:]
	}
	return out
}

func seenHashes(b *MemberBody) []chainHash {
	out := make([]chainHash, 0, len(b.Seen)+1)
	for _, s := range b.Seen {
		var h chainHash
		copy(h[:], s)
		out = append(out, h)
	}
	return out
}

// holders are the members whose role is name, in a fixed order.
func (s *memberState) holders(name string) []types.PeerID {
	var out []types.PeerID
	for id, r := range s.roles {
		if r.Name == name {
			out = append(out, id)
		}
	}
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i][:], out[j][:]) < 0 })
	return out
}

// lostBy are the permissions a change from had to now takes; a lower rank takes those that go by rank.
func lostBy(had, now Role) uint32 {
	lost := had.Perms &^ now.Perms
	if now.Rank < had.Rank {
		lost |= had.Perms & (PermKick | PermBan | PermManageRoles)
	}
	return lost
}

// memberNeed are the permissions a membership event takes; none for one's own joining and leaving.
func memberNeed(author types.PeerID, b *MemberBody) uint32 {
	target, _ := pubToID(b.Member)
	switch b.Action {
	case MemberJoin:
		if target != author {
			return PermManageRoles
		}
	case MemberRole, MemberDefine:
		return PermManageRoles
	case MemberRemove:
		if target != author {
			return PermKick
		}
	case MemberBan, MemberUnban:
		return PermBan
	case MemberTimeout:
		return PermKick
	case MemberInvite:
		if b.Invite.GetRevoked() {
			return PermManageRoles
		}
		if b.Invite.GetRole() != "" {
			return PermInvite | PermManageRoles
		}
		return PermInvite
	}
	return 0
}

// eventNeed are the permissions an event other than a membership one takes, of those a role definition can
// take back; ownTarget: what it acts on is its author's.
func eventNeed(e *Event, ownTarget bool) uint32 {
	switch e.Kind {
	case KindDelete:
		if !ownTarget {
			return PermDelete
		}
	case KindThread:
		if !ownTarget {
			return PermDelete | PermManageChannels
		}
	case KindPin:
		return PermPin
	case KindChannel, KindProfile, KindSound:
		return PermManageChannels
	case KindGroupMeta, KindGroupLook:
		return PermManageGroup
	case KindPollVote, KindPollClose:
		return PermSend
	case KindPixel:
		var b PixelBody
		if proto.Unmarshal(e.Body, &b) == nil {
			switch b.Op.(type) {
			case *PixelBody_Cfg:
				return PermManageChannels
			case *PixelBody_Clear:
				return PermDelete
			}
		}
	}
	return 0
}

// cutsNow are the cuts of the history as it counts.
func (m *members) cutsNow(rules GroupRules, c Conv) []*cut {
	excl := m.excluded(rules, c)
	if m.exclKnown && m.cutList != nil {
		return m.cutList
	}
	out := m.cuts(rules, c, excl)
	if m.exclKnown {
		m.cutList = out
		if m.cutList == nil {
			m.cutList = []*cut{}
		}
	}
	return out
}

// selfJoin is a member's own coming back. No cut takes it away: whether one who left or was removed
// may come back is for the state it meets (a ban, an invitation).
func selfJoin(ev memberEv) bool {
	target, ok := pubToID(ev.body.Member)
	return ok && ev.body.Action == MemberJoin && target == ev.author
}

// dropRosters takes away the founder's rosters that a cut of the founder covers. The history starts
// at the first one left, so this comes first: in a history started by a roster signed afterwards and
// placed earlier, the cut would not even be allowed. Each roster is tried as the start in log order,
// and the cuts found there that speak of the founder are held against the other rosters.
func (m *members) dropRosters(rules GroupRules, c Conv, excl map[pos]bool) {
	founder, ok := rules.Founder(c)
	if _, pinned := startOf(rules, c); !ok || pinned {
		return // the group's id names its start: no other roster is ever weighed as one
	}
	for fell := true; fell; {
		fell = false
		var starts []int
		for i, ev := range m.evs {
			if ev.body.Action == MemberRoster && ev.author == founder && !excl[ev.at] {
				starts = append(starts, i)
			}
		}
		if len(starts) < 2 {
			return
		}
		for _, i := range starts {
			for _, k := range m.cutsFrom(rules, c, excl, i) {
				if k.target != founder {
					continue
				}
				for _, j := range starts {
					if j != i && m.covers(k, m.evs[j].signed(), m.evs[j].at, false, 0) {
						excl[m.evs[j].at], fell = true, true
					}
				}
			}
			if fell {
				break
			}
		}
	}
}

// excluded are the membership events that count for nothing because their author was cut off. It
// depends on the set of events alone, so every copy finds the same.
//
// The cut that takes them away may sit after them in the log's order, so the history is read until
// nothing more falls. One cut is applied at a time, the one made by the highest rank first (a cut
// takes a higher rank than its target's, the member's own leaving apart): what a cut member forges
// to cut others falls before it is looked at. The roster the history stands on is not taken away:
// a cut of the founder drops other rosters (dropRosters), and a copy that lacks a link of the
// founder's chain keeps its history.
func (m *members) excluded(rules GroupRules, c Conv) map[pos]bool {
	if m.exclKnown {
		return m.excl // asked at every walk of the history, so without asking for the founder again
	}
	excl := map[pos]bool{}
	pinned, isPinned := startOf(rules, c)
	for _, ev := range m.evs { // what a removed device signed
		if !(isPinned && bytes.Equal(ev.origin, pinned)) && m.deviceCut(ev.author, ev.hash, ev.device) {
			excl[ev.at] = true
		}
	}
	m.dropRosters(rules, c, excl)
	for {
		ri := m.rosterIndex(rules, c, excl)
		cuts := m.cutsFrom(rules, c, excl, ri)
		sort.SliceStable(cuts, func(i, j int) bool {
			if cuts[i].rank != cuts[j].rank {
				return cuts[i].rank > cuts[j].rank
			}
			return cuts[i].at.less(cuts[j].at)
		})
		fell := false
		for _, k := range cuts {
			for i, ev := range m.evs {
				if i == ri || excl[ev.at] || ev.at == k.at || ev.author != k.target || selfJoin(ev) {
					continue
				}
				if m.covers(k, ev.signed(), ev.at, false, memberNeed(ev.author, ev.body)) {
					excl[ev.at], fell = true, true
				}
			}
			if fell {
				break
			}
		}
		if !fell {
			break
		}
	}
	// kept once the founder is known (it does not change): until then there is no history to weigh
	_, known := rules.Founder(c)
	m.excl, m.exclKnown, m.cutList = excl, known, nil
	return excl
}

// cutOff reports whether an event of that kind by author, at p, is taken away by a removal, a ban,
// a demotion or their leaving (see covers). Membership events are weighed in excluded.
func (m *members) cutOff(rules GroupRules, c Conv, author types.PeerID, s signedAt, p pos, kind uint32, need uint32) bool {
	for _, k := range m.cutsNow(rules, c) {
		if k.target == author && m.covers(k, s, p, ownContent(kind), need) {
			return true
		}
	}
	return false
}

// forget takes back what weighing an event that was not kept did to the history held in memory.
func (l *Log) forget(t *txn, e *Event, at pos) {
	if e.Kind == KindMember {
		l.membersOf(t.bc).remove(at)
	}
}
