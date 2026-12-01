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

// strippable are the kinds whose events may travel without their body: a deleted message, its edits,
// and a reach record a newer one replaced. For every other kind the body says what the event does
// (who is banned, which role, what the close lets through): anybody who holds an event can cut its
// body off without breaking the signature, so such a copy is not an event the log may keep. Kept,
// even refused, it would fill its author's number and sync would never bring the full one.
func strippable(kind uint32) bool {
	return kind == KindMsg || kind == KindEdit || kind == KindReach
}

// metaClean marks a conversation whose stored events hold no bodyless copy of another kind.
const metaClean = 1

// heal drops the bodyless copies a build before this one kept, so that sync asks for their numbers
// again and the full events apply.
func (l *Log) heal(c Conv) {
	l.mu.Lock()
	ch := l.healLocked(c, l.bc(c.ID))
	l.mu.Unlock()
	l.notify(ch)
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
			dels = append(dels, en.Key, indexKey(bc, id.String()))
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
			k := eventKey(bc, l.ba(peerHex(AuthorID(e))), e.Seq)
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

// dupKey is one number of one author.
type dupKey struct {
	author types.PeerID
	seq    uint64
}

// markDup records that two different events are held under one number of an author.
func (m *members) markDup(author types.PeerID, seq uint64) {
	if m.dups == nil {
		m.dups = map[dupKey]bool{}
	}
	m.dups[dupKey{author, seq}] = true
	m.exclKnown = false
}

// forget takes back what weighing an event that was not kept did to the history held in memory.
func (l *Log) forget(t *txn, e *Event, at pos) {
	if e.Kind != KindMember && t.marked == nil {
		return
	}
	m := l.membersOf(t.bc)
	if e.Kind == KindMember {
		m.remove(at)
	}
	if t.marked != nil {
		delete(m.dups, *t.marked)
		m.exclKnown = false
	}
}

// cut is an allowed removal, ban or leaving: what the member signs beyond it does not count.
type cut struct {
	target   types.PeerID
	upto     uint64 // the last number that counts
	at       pos
	rank     int // the rank of who made it, at that point
	rejoined bool
	back     pos // where the member was let in again
}

// ownContent are the kinds that change nothing but what their author shows.
func ownContent(kind uint32) bool { return kind == KindMsg || kind == KindEdit || kind == KindReact }

// covers reports whether the cut takes away an event of its target numbered seq at p. dup: two
// different events are held under that number. An author picks the clock of their events, so a
// removed one could place new ones before the removal; their numbers only grow, so a number above
// the cut's is refused. Signing a second event under a number already used would pass that, and
// which of the two the remover saw cannot be told: neither counts. A leaving (selfLeave) is not
// undone this way: whoever wrote it, it takes away only its author's own place. Of a member who was
// let in again, a number used twice takes away only what decides rights: one who comes back without
// their old copy numbers from one again, and what they wrote before stays.
func (k cut) covers(seq uint64, p pos, dup, selfLeave, content bool) bool {
	if k.rejoined && k.back.less(p) {
		return false
	}
	return seq > k.upto || (dup && !selfLeave && !(content && k.rejoined))
}

// cuts are the allowed cuts of the history when the events in excl count for nothing.
func (m *members) cuts(rules GroupRules, c Conv, excl map[pos]bool) []cut {
	return m.cutsFrom(rules, c, excl, m.rosterIndex(rules, c, excl))
}

// cutsFrom is cuts of the history that starts at the roster at ri.
func (m *members) cutsFrom(rules GroupRules, c Conv, excl map[pos]bool, ri int) []cut {
	var out []cut
	rank := 0
	m.replay(rules, c, excl, ri, func(ev memberEv, before *memberState) {
		if before != nil {
			rank = before.roles[ev.author].Rank
		}
	}, func(ev memberEv, allowed bool) {
		if !allowed {
			return
		}
		target, ok := pubToID(ev.body.Member)
		if !ok {
			return
		}
		switch ev.body.Action {
		case MemberRemove, MemberBan:
			upto := ev.body.UptoSeq
			if ev.author == target {
				upto = ev.seq // they left: nothing of theirs after the leaving counts
			}
			if upto > 0 {
				out = append(out, cut{target: target, upto: upto, at: ev.at, rank: rank})
			}
		case MemberJoin:
			for i := range out {
				if out[i].target == target && !out[i].rejoined {
					out[i].rejoined, out[i].back = true, ev.at
				}
			}
		}
	})
	return out
}

// selfJoin is a member's own coming back. No cut takes it away: whether one who left or was removed
// may come back is for the state it meets (a ban, an invitation).
func selfJoin(ev memberEv) bool {
	target, ok := pubToID(ev.body.Member)
	return ok && ev.body.Action == MemberJoin && target == ev.author
}

func selfLeave(ev memberEv) bool {
	target, ok := pubToID(ev.body.Member)
	return ok && ev.body.Action == MemberRemove && target == ev.author
}

// dropRosters takes away the founder's rosters that a cut of the founder covers. The history starts
// at the first one left, so this comes first: in a history started by a roster signed afterwards and
// placed earlier, the cut would not even be allowed. Each roster is tried as the start in log order,
// and the cuts found there that speak of the founder are held against the other rosters.
func (m *members) dropRosters(rules GroupRules, c Conv, excl map[pos]bool) {
	founder, ok := rules.Founder(c)
	if !ok {
		return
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
					if j != i && k.covers(m.evs[j].seq, m.evs[j].at, false, false, false) {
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
// to cut others falls before it is looked at. The founder's roster is never taken away by a second
// event under its number: the whole history stands on it.
func (m *members) excluded(rules GroupRules, c Conv) map[pos]bool {
	if m.exclKnown {
		return m.excl // asked at every walk of the history, so without asking for the founder again
	}
	excl := map[pos]bool{}
	m.dropRosters(rules, c, excl)
	for {
		cuts := m.cuts(rules, c, excl)
		sort.SliceStable(cuts, func(i, j int) bool {
			if cuts[i].rank != cuts[j].rank {
				return cuts[i].rank > cuts[j].rank
			}
			return cuts[i].at.less(cuts[j].at)
		})
		fell := false
		for _, k := range cuts {
			for _, ev := range m.evs {
				if excl[ev.at] || ev.at == k.at || ev.author != k.target || selfJoin(ev) {
					continue
				}
				dup := m.dups[dupKey{ev.author, ev.seq}] && ev.body.Action != MemberRoster
				if k.covers(ev.seq, ev.at, dup, selfLeave(ev), false) {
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
	m.excl, m.exclKnown = excl, known
	return excl
}

// cutOff reports whether an event of that kind numbered seq by author, at p, is taken away by a removal,
// a ban or their leaving (see cut.covers). Membership events are weighed in excluded.
func (m *members) cutOff(rules GroupRules, c Conv, author types.PeerID, seq uint64, p pos, kind uint32) bool {
	dup := m.dups[dupKey{author, seq}]
	for _, k := range m.cuts(rules, c, m.excluded(rules, c)) {
		if k.target == author && k.covers(seq, p, dup, false, ownContent(kind)) {
			return true
		}
	}
	return false
}

// reused reports whether e came under a number another stored event of its author has, from an
// author some cut speaks of: what the first one did has to be weighed again.
func (l *Log) reused(c Conv, bc string, e *Event) bool {
	rules := l.groupRules()
	if c.Kind != KindGroup || rules == nil {
		return false
	}
	m := l.membersOf(bc)
	author := AuthorID(e)
	if !m.dups[dupKey{author, e.Seq}] {
		return false
	}
	for _, k := range m.cuts(rules, c, m.excluded(rules, c)) {
		if k.target == author {
			return true
		}
	}
	return false
}

// taken reports whether another event is stored under the number of e (the caller has checked that
// e itself is not held).
func (l *Log) taken(bc string, e *Event) bool {
	k := eventKey(bc, l.ba(peerHex(AuthorID(e))), e.Seq)
	if !l.st.Exists(k) {
		return false
	}
	raw, err := l.st.Get(k)
	if err != nil {
		return false
	}
	other, id, err := Decode(raw)
	return err == nil && (id != idOf(e) || !bytes.Equal(other.Sig, e.Sig))
}
