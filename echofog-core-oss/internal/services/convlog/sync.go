package convlog

import (
	"bytes"
	"encoding/hex"
	"math/rand/v2"

	"github.com/echofog/echofog-core/pkg/api/types"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

const (
	// syncPageBytes bounds the events of one Events message of a log that was told no limit of its
	// transport (SetSizeLimits).
	syncPageBytes = 200 << 10
	// syncAnswerBytes bounds the answer to one Want; the asker asks again for the rest (More).
	// A Want is ~50 bytes: at 2 MiB, 40 of them in 10 s made a member pull 80 MiB out of another.
	syncAnswerBytes = 256 << 10
	// Wants answered per peer: a burst that covers an honest catch-up of a few MiB, then one a
	// second. A Want over the limit gets no answer; the asker's next round (Hello) goes on.
	wantBurst = 16
	wantRate  = 1.0
)

// Resolver maps a conversation id a peer names to the local conversation, for groups (direct
// chats are resolved by the log itself). It reports false for a conversation we are not in.
type Resolver func(ConvID) (Conv, bool)

// EncodeSync serialises a sync message.
func EncodeSync(m *Sync) ([]byte, error) { return proto.Marshal(m) }

// DecodeSync parses a sync message.
func DecodeSync(raw []byte) (*Sync, error) {
	var m Sync
	if err := proto.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// Hello is the opening of a sync with a peer: one fingerprint per conversation we share.
func (l *Log) Hello(convs []Conv) *Sync {
	for _, c := range convs {
		l.heal(c)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	h := &Hello{}
	for _, c := range convs {
		bc := l.bc(c.ID)
		h.Items = append(h.Items, helloItem(c, l.loadMeta(bc, c), l.tips(bc), false))
	}
	return &Sync{M: &Sync_Hello{Hello: h}}
}

func (l *Log) resolve(from types.PeerID, id []byte, groups Resolver) (Conv, bool) {
	var cid ConvID
	if len(id) != convIDLen {
		return Conv{}, false
	}
	copy(cid[:], id)
	if dm := DMConv(l.self, from); dm == cid {
		l.heal(DM(l.self, from))
		return DM(l.self, from), true
	}
	if groups != nil {
		if c, ok := groups(cid); ok && c.Kind == KindGroup {
			l.heal(c)
			return c, true
		}
	}
	return Conv{}, false
}

// HandleSync answers a sync message from a peer. The replies go back to that peer.
func (l *Log) HandleSync(from types.PeerID, m *Sync, groups Resolver) []*Sync {
	switch x := m.M.(type) {
	case *Sync_Hello:
		var out []*Sync
		for _, it := range x.Hello.GetItems() {
			c, ok := l.resolve(from, it.Conv, groups)
			if !ok || !l.Participant(c, from) {
				continue
			}
			l.mu.Lock()
			bc := l.bc(c.ID)
			meta, tips := l.loadMeta(bc, c), l.tips(bc)
			out = append(out, answerHello(c, meta, tips, meta.bareFloors(), it)...)
			l.mu.Unlock()
		}
		return out
	case *Sync_Ihave:
		c, ok := l.resolve(from, x.Ihave.GetConv(), groups)
		if !ok || !l.Participant(c, from) {
			return nil
		}
		if l.Behind(c, x.Ihave.GetHave()) {
			return []*Sync{l.Ask(c)}
		}
		return nil
	case *Sync_Want:
		c, ok := l.resolve(from, x.Want.GetConv(), groups)
		if !ok || !l.Participant(c, from) {
			return nil
		}
		if !l.wants.AllowAt(from, 1, l.now()) {
			return nil
		}
		return l.answer(c, x.Want.GetHave(), authorRange{x.Want.GetFrom(), x.Want.GetTo()})
	case *Sync_Events:
		c, ok := l.resolve(from, x.Events.GetConv(), groups)
		if !ok || !l.Participant(c, from) {
			return nil
		}
		l.mu.Lock()
		before := l.digestLocked(c, l.bc(c.ID))
		l.mu.Unlock()
		for _, raw := range x.Events.GetEvents() {
			_, _, _ = l.ingest(c, raw, false) // a bad event does not stop the others
		}
		l.RebuildIfNeeded(c)
		l.mu.Lock()
		bc := l.bc(c.ID)
		meta, tips := l.loadMeta(bc, c), l.tips(bc)
		progressed := !bytes.Equal(digestOf(meta, tips), before)
		var want []*Sync
		// more pages, or an event just taken names one we lack. A page that held nothing we could
		// take would only come again.
		if progressed && (x.Events.GetMore() || hasGaps(tips)) {
			// the next page goes on from what is held (no floors): asking again from below a tombstone would only
			// repeat the page. A log grown large on a whole answer compares buckets, unless it has such tombstones.
			if r := (authorRange{x.Events.GetFrom(), x.Events.GetTo()}); r.whole() && large(meta, tips) && len(meta.Bare) == 0 {
				want = []*Sync{askFor(c, meta, tips, nil)}
			} else {
				want = wantParts(c, meta, tips, nil, r)
			}
		}
		l.mu.Unlock()
		return want
	}
	return nil
}

// Want asks a peer for what we lack in c.
func (l *Log) Want(c Conv) *Sync {
	l.heal(c)
	l.mu.Lock()
	defer l.mu.Unlock()
	bc := l.bc(c.ID)
	meta := l.loadMeta(bc, c)
	return wantOf(c, meta, l.tips(bc), meta.bareFloors())
}

func wantOf(c Conv, meta *Meta, tips map[string]*authorTips, floors map[string]uint64) *Sync {
	w := &Want{Conv: append([]byte(nil), c.ID[:]...)}
	for _, author := range authorsOf(meta, tips) {
		if have := haveOf(meta, tips, floors, author); have != nil {
			w.Have = append(w.Have, have)
		}
	}
	return &Sync{M: &Sync_Want{Want: w}}
}

// answer sends the asker every event we hold above what it has, author by author.
func (l *Log) answer(c Conv, have []*Have, asked authorRange) []*Sync {
	theirs := map[string]uint64{}
	states := map[string][]byte{}
	var missing []chainHash
	for _, h := range have {
		a := hex.EncodeToString(h.GetAuthor()) + hex.EncodeToString(h.GetLane())
		theirs[a], states[a] = h.GetSeq(), h.GetState()
		for i, m := range h.GetMissing() {
			if i < maxMissing && len(m) == hashLen {
				missing = append(missing, chainHash(m))
			}
		}
	}
	l.mu.Lock()
	bc := l.bc(c.ID)
	meta, tips := l.loadMeta(bc, c), l.tips(bc)
	l.mu.Unlock()

	var out []*Sync
	newPage := func() *Events { return &Events{Conv: append([]byte(nil), c.ID[:]...), From: asked.from, To: asked.to} }
	page := newPage()
	extra := asked.size()
	fits := l.sizes().sync
	size, total := 0, 0 // the events of the page, as they are encoded in it
	flush := func() {
		if len(page.Events) > 0 {
			out = append(out, &Sync{M: &Sync_Events{Events: page}})
		}
		page = newPage()
		size = 0
	}
	unsound, seen := false, l.damageSeen()
	add := func(raw []byte) bool {
		if !sound(c, raw, true) {
			unsound = true // not handed on; set aside below
			return true
		}
		raw = l.Shareable(c, raw)
		if total+len(raw) > syncAnswerBytes {
			return false
		}
		n := eventBytes(len(raw))
		switch {
		case fits == nil:
			if size+len(raw) > syncPageBytes {
				flush()
			}
		case !fitsPage(fits, eventBytes(len(raw))+extra):
			l.oversized(c, raw, "an event fits no message, a comparison leaves it out")
			return true
		case !fitsPage(fits, size+n+extra):
			flush()
		}
		page.Events = append(page.Events, raw)
		size += n
		total += len(raw)
		return true
	}

	// membership first: it decides what the other events may do, so they apply right the first time
	// instead of waiting for a rebuild
	sent := map[string]bool{}
	full := false
	if c.Kind == KindGroup {
		if entries, err := l.st.FindValues(memberPrefix(bc), 0); err == nil {
			for _, en := range entries {
				e, _, err := Decode(en.Value)
				if err != nil || e.Seq <= theirs[writerOf(e)] || !asked.hasHex(writerOf(e)) {
					continue
				}
				if !add(en.Value) {
					full = true
					break
				}
				sent[string(en.Value)] = true
			}
		}
	}
	for author, max := range meta.Max {
		if full {
			break
		}
		from := theirs[author]
		if max <= from || !asked.hasHex(author) {
			continue
		}
		ba := l.ba(author)
		entries, err := l.st.FindValuesSeek(eventPrefix(bc, ba), eventKey(bc, ba, from+1), 0)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if sent[string(e.Value)] {
				continue
			}
			if !add(e.Value) {
				full = true
				break
			}
		}
		if full {
			break
		}
	}
	if !full {
		of := tips
		if !asked.whole() {
			of = map[string]*authorTips{}
			for author, t := range tips {
				if asked.hasHex(author) {
					of[author] = t
				}
			}
		}
		full = !l.answerTips(bc, of, theirs, states, missing, sent, add)
	}
	flush()
	if full && len(out) > 0 {
		out[len(out)-1].GetEvents().More = true
	}
	if unsound || l.damageSeen() != seen {
		l.mu.Lock()
		ch := l.mendLocked(c, bc, unsound)
		l.mu.Unlock()
		l.notify(ch)
	}
	return out
}

// eventBytes is what an event of n bytes takes in an Events message.
func eventBytes(n int) int { return protowire.SizeTag(2) + protowire.SizeBytes(n) }

// fitsPage says whether a page whose events take n bytes travels, with the mark that more follows
// and without it.
func fitsPage(fits func(int) bool, n int) bool {
	events := protowire.SizeTag(1) + protowire.SizeBytes(convIDLen) + n
	more := protowire.SizeTag(3) + 1
	whole := func(m int) int { return protowire.SizeTag(3) + protowire.SizeBytes(m) } // as the field of a Sync
	return fits(whole(events)) && fits(whole(events+more))
}

// answerTips sends what the numbers above do not reach: the events asked for by hash, and for an
// author whose tips differ from the asker's, those at our heads. It reports false when the answer
// is full. The order is not fixed, so that a flood of branches does not hold the same ones back
// every time.
func (l *Log) answerTips(bc string, tips map[string]*authorTips, theirs map[string]uint64, states map[string][]byte, missing []chainHash,
	sent map[string]bool, add func([]byte) bool) bool {
	give := func(h chainHash) bool {
		l.mu.Lock()
		raw, e, fork := l.eventByHash(bc, h)
		l.mu.Unlock()
		// one above the asker's number, in its own place, goes with its number
		if raw == nil || sent[string(raw)] || (!fork && e.Seq > theirs[writerOf(e)]) {
			return true
		}
		sent[string(raw)] = true
		return add(raw)
	}
	for _, h := range missing {
		if !give(h) {
			return false
		}
	}
	for author, t := range tips {
		if bytes.Equal(t.state(), states[author]) {
			continue
		}
		heads := append([]chainHash(nil), t.heads...)
		rand.Shuffle(len(heads), func(i, j int) { heads[i], heads[j] = heads[j], heads[i] })
		for _, h := range heads {
			if !give(h) {
				return false
			}
		}
	}
	return true
}

// Announce is an IHave of c: the newest seq held of each of authors (peer ids).
func (l *Log) Announce(c Conv, authors []types.PeerID) *Sync {
	l.mu.Lock()
	defer l.mu.Unlock()
	meta := l.loadMeta(l.bc(c.ID), c)
	ih := &IHave{Conv: append([]byte(nil), c.ID[:]...)}
	for _, a := range authors {
		for _, w := range meta.writers(a) {
			_, lane := splitWriter(w)
			if raw, err := hex.DecodeString(lane); err == nil && meta.Max[w] > 0 {
				ih.Have = append(ih.Have, &Have{Author: append([]byte(nil), a[:]...), Lane: raw, Seq: meta.Max[w]})
			}
		}
	}
	return &Sync{M: &Sync_Ihave{Ihave: ih}}
}

// Behind reports whether a peer holds events of c we lack, by what it announced.
func (l *Log) Behind(c Conv, have []*Have) bool {
	l.heal(c)
	l.mu.Lock()
	defer l.mu.Unlock()
	meta := l.loadMeta(l.bc(c.ID), c)
	floors := meta.bareFloors()
	for _, h := range have {
		if len(h.GetAuthor()) != len(types.PeerID{}) {
			continue
		}
		if haveSeq(meta, floors, hex.EncodeToString(h.GetAuthor())+hex.EncodeToString(h.GetLane())) < h.GetSeq() {
			return true
		}
	}
	return false
}

// MaxAnnouncedHeads bounds the heads an announcement names.
const MaxAnnouncedHeads = 8

// News announces the event raw of c: its full hash and the heads of its author (services.md
// §11.1). It is nil for what does not decode.
func (l *Log) News(c Conv, raw []byte) *Sync {
	e, _, err := Decode(raw)
	if err != nil {
		return nil
	}
	h := hashOf(e)
	ih := &IHave{Conv: append([]byte(nil), c.ID[:]...), Event: h[:]}
	l.mu.Lock()
	defer l.mu.Unlock()
	if t := l.tips(l.bc(c.ID))[writerOf(e)]; t != nil {
		for _, x := range t.heads {
			if len(ih.Heads) == MaxAnnouncedHeads {
				break
			}
			ih.Heads = append(ih.Heads, append([]byte(nil), x[:]...))
		}
	}
	return &Sync{M: &Sync_Ihave{Ihave: ih}}
}

// Lacks reports whether some event named by its full hash is not held in c.
func (l *Log) Lacks(c Conv, hashes [][]byte) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	bc := l.bc(c.ID)
	for _, h := range hashes {
		if len(h) == hashLen && !l.holds(bc, chainHash(h)) {
			return true
		}
	}
	return false
}
