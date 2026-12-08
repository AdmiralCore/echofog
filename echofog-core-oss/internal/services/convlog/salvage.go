package convlog

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"log/slog"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/storage"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// A stored record can be damaged: a power cut, a bad sector, another program. What is derived from the events is
// computed again; an event is set aside under pfxQuarantine and its number leaves the version vector, so that the
// sync asks the others for it like for any one it lacks.

const pfxQuarantine = "cl/zz/" // bc/<the key it had> -> the bytes that read but do not check, or nothing

// The list of conversations is made of their counter records, which are also the only place that says who a
// conversation is with: events carry its id alone. So that is kept a second time, once, under pfxWho.
const pfxWho = "cl/w/" // bc -> Conv

func whoKey(bc string) []byte { return bs(pfxWho + bc) }

// whoEntry is the record of who c is, when it is not stored yet.
func (l *Log) whoEntry(c Conv, bc string) (storage.Entry, bool) {
	if _, ok := l.st.(storage.Salvager); !ok || l.st.Exists(whoKey(bc)) {
		return storage.Entry{}, false
	}
	raw, err := json.Marshal(c)
	return storage.Entry{Key: whoKey(bc), Value: raw}, err == nil
}

// noteWho writes the record for a conversation stored before there was one.
func (l *Log) noteWho(m Meta) {
	var c Conv
	switch m.Kind {
	case KindGroup:
		c = Group(m.Group)
	case KindDM:
		raw, err := hex.DecodeString(m.Peer)
		var p types.PeerID
		if err != nil || len(raw) != len(p) {
			return
		}
		copy(p[:], raw)
		c = DM(l.self, p)
	default:
		return
	}
	if c.ID.String() != m.Conv {
		return
	}
	if e, ok := l.whoEntry(c, l.bc(c.ID)); ok {
		_ = l.st.Set(e.Key, e.Value)
	}
}

// nameOf finds who the conversation at bc is: by the record of it, and for a direct chat by an event of the other
// side.
func (l *Log) nameOf(st storage.Salvager, bc string) (Conv, bool) {
	if raw, err := l.st.Get(whoKey(bc)); err == nil {
		var c Conv
		if json.Unmarshal(raw, &c) == nil && l.bc(c.ID) == bc {
			return c, true
		}
	}
	events, _, err := st.Salvage(bs(pfxEvent + bc + "/"))
	if err != nil {
		return Conv{}, false
	}
	for _, en := range events {
		e, _, err := Decode(en.Value)
		if err != nil {
			continue
		}
		if author := AuthorID(e); author != l.self {
			if c := DM(l.self, author); bytes.Equal(e.Conv, c.ID[:]) && l.bc(c.ID) == bc {
				return c, true
			}
		}
	}
	return Conv{}, false
}

// restoring keeps a conversation in the list when its counters could not be computed again yet: it is marked, and
// the sync and the next rebuild fill it. Call with l.mu held.
func (l *Log) restoring(c Conv, bc string) {
	if raw, err := l.st.Get(metaKey(bc)); err == nil && json.Valid(raw) {
		return
	}
	m := newMeta(c)
	m.Rebuild, m.Restoring = true, true
	if raw, err := json.Marshal(m); err == nil {
		_ = l.st.Set(metaKey(bc), raw)
	}
}

// mendList sets right the conversations whose counter record is damaged, so that they are listed again.
func (l *Log) mendList() {
	st, ok := l.st.(storage.Salvager)
	if !ok {
		return
	}
	good, damaged, err := st.Salvage(bs(pfxMeta))
	if err != nil {
		return
	}
	for _, en := range good {
		if !json.Valid(en.Value) {
			damaged = append(damaged, en.Key)
		}
	}
	for _, k := range damaged {
		bc := string(k[len(pfxMeta):])
		c, ok := l.nameOf(st, bc)
		if !ok {
			slog.Warn("convlog: a conversation is damaged beyond naming")
			continue
		}
		l.mu.Lock()
		l.mended.Delete(bc)
		l.mendLocked(c, bc, false) // no notice: the caller reads the list next
		l.restoring(c, bc)
		l.mu.Unlock()
	}
}

// damageSeen is how many damaged values the storage has met.
func (l *Log) damageSeen() uint64 {
	if st, ok := l.st.(storage.Salvager); ok {
		_, n := st.Damage()
		return n
	}
	return 0
}

// mend looks over the stored records of c when there is a reason to: the last run ended without closing the store,
// or a read has met a damaged value since c was looked over. After a clean stop the records are read as they are
// used, and not all of them for nothing. Only a storage that can tell a damaged record from a missing one is
// looked over.
func (l *Log) mend(c Conv) {
	bc := l.bc(c.ID)
	if at, done := l.mended.Load(bc); done && l.damageSeen() <= at.(uint64) {
		return
	}
	l.mu.Lock()
	ch := l.mendLocked(c, bc, false)
	l.mu.Unlock()
	l.notify(ch)
}

// mendLocked does the work of mend; verify also checks the signature of every event, which is for when one of
// them is known to be bad. Call with l.mu held.
func (l *Log) mendLocked(c Conv, bc string, verify bool) *Change {
	st, ok := l.st.(storage.Salvager)
	if !ok || (c.Kind == KindGroup && l.groupRules() == nil) {
		return nil // nothing to weigh it by yet: looked at again
	}
	if !verify {
		unclean, seen := st.Damage()
		at, done := l.mended.Load(bc)
		if done && seen <= at.(uint64) {
			return nil
		}
		if !done && !unclean {
			// the counters are looked at always: written over a damaged record they would start from nothing
			if l.st.Exists(metaKey(bc)) {
				_, _ = l.st.Get(metaKey(bc))
			}
			if _, seen = st.Damage(); seen == 0 {
				l.mended.Store(bc, seen)
				return nil
			}
		}
	}
	// blinded ids have one length: the prefix is this conversation's record alone
	_, lostMeta, err := st.Salvage(metaKey(bc))
	if err != nil {
		return nil
	}
	broken := len(lostMeta) > 0
	if l.st.Exists(metaKey(bc)) && !broken {
		raw, err := l.st.Get(metaKey(bc))
		var m Meta
		broken = err != nil || json.Unmarshal(raw, &m) != nil
	}

	// the events
	var bad []storage.Entry // key and, when it reads, what it holds
	for _, prefix := range [][]byte{bs(pfxEvent + bc + "/"), forkPrefix(bc)} {
		good, damaged, err := st.Salvage(prefix)
		if err != nil {
			return nil
		}
		for _, k := range damaged {
			bad = append(bad, storage.Entry{Key: k})
		}
		for _, en := range good {
			if !sound(c, en.Value, verify) {
				bad = append(bad, en)
			}
		}
	}

	// what is derived from them, and the membership copies
	var drop [][]byte
	lostMember := false
	for _, pfx := range []string{pfxIndex, pfxOrder, pfxView, pfxThread, pfxPin, pfxMember, pfxDevice, pfxChan, pfxChanO, pfxAtt,
		pfxPixel, pfxAva, pfxKEM, pfxReach, pfxLink, pfxTip, pfxNext, pfxMemProf, pfxPark} {
		_, damaged, err := st.Salvage(bs(pfx + bc + "/"))
		if err != nil {
			return nil
		}
		drop = append(drop, damaged...)
		lostMember = lostMember || (pfx == pfxMember && len(damaged) > 0)
	}
	for _, k := range [][]byte{profileKey(bc), soundKey(bc), groupMetaKey(bc), groupLookKey(bc), closeKey(bc), whoKey(bc)} {
		if _, damaged, err := st.Salvage(k); err == nil {
			drop = append(drop, damaged...)
		}
	}
	l.mended.Store(bc, l.damageSeen())
	if !broken && len(bad) == 0 && len(drop) == 0 {
		return nil
	}
	slog.Warn("convlog: damaged records, computing the conversation again", "conv", c.ID.String()[:8],
		"events", len(bad), "other", len(drop), "counters", broken)

	for _, en := range bad {
		if err := l.quarantine(bc, en); err != nil {
			l.mended.Delete(bc)
			return nil
		}
	}
	if broken {
		drop = append(drop, metaKey(bc))
	}
	if err := l.writeChunked(nil, drop); err != nil {
		l.mended.Delete(bc)
		return nil
	}
	meta := l.loadMeta(bc, c)
	meta.Rebuild = true // run again after a stop
	meta.Restoring = broken
	raw, err := json.Marshal(meta)
	if err != nil || l.st.Set(metaKey(bc), raw) != nil {
		l.mended.Delete(bc)
		return nil
	}
	if lostMember {
		l.restoreMembers(bc)
	}
	delete(l.members, bc)
	ch, err := l.rebuildLocked(c, bc)
	if err != nil {
		slog.Warn("convlog: rebuild after damage", "conv", c.ID.String()[:8], "err", err)
	}
	return ch
}

// sound reports whether stored bytes are an event of c.
func sound(c Conv, raw []byte, verify bool) bool {
	if verify {
		e, _, err := Decode(raw)
		return err == nil && bytes.Equal(e.Conv, c.ID[:])
	}
	var e Event
	return proto.Unmarshal(raw, &e) == nil && bytes.Equal(e.Conv, c.ID[:])
}

// quarantine sets a bad event aside, with the links of its chain, so that it counts as one we lack.
func (l *Log) quarantine(bc string, en storage.Entry) error {
	dels := [][]byte{en.Key}
	prefix := bs(pfxEvent + bc + "/")
	if rest, ok := bytes.CutPrefix(en.Key, prefix); ok && len(rest) > 9 {
		ba, seq := string(rest[:len(rest)-9]), binary.BigEndian.Uint64(rest[len(rest)-8:])
		// its id is what the index says of this author and number
		index := bs(pfxIndex + bc + "/")
		entries, err := l.st.FindValues(index, 0)
		if err != nil {
			return err
		}
		for _, x := range entries {
			var ie indexEntry
			if json.Unmarshal(x.Value, &ie) != nil || ie.S != seq || ie.F || l.ba(ie.A) != ba {
				continue
			}
			id := string(x.Key[len(index):])
			link := bs(pfxLink + bc + "/" + id)
			if rec, err := l.st.Get(link); err == nil && len(rec) >= 2*hashLen {
				dels = append(dels, nextKey(bc, ba, chainHash(rec[hashLen:2*hashLen])))
			}
			dels = append(dels, link, x.Key)
			members, err := l.st.FindValues(memberPrefix(bc), 0)
			if err != nil {
				return err
			}
			for _, m := range members {
				if bytes.HasSuffix(m.Key, bs("/"+id)) {
					dels = append(dels, m.Key)
				}
			}
		}
	}
	aside := storage.Entry{Key: key(bs(pfxQuarantine+bc+"/"), en.Key), Value: en.Value}
	return storage.WriteBatch(l.st, []storage.Entry{aside}, dels)
}

// restoreMembers writes the membership copies again from the events.
func (l *Log) restoreMembers(bc string) {
	entries, err := l.st.FindValues(bs(pfxEvent+bc+"/"), 0)
	if err != nil {
		return
	}
	for _, en := range entries {
		e, id, err := Decode(en.Value)
		if err == nil && e.Kind == KindMember {
			_ = l.st.Set(memberKey(bc, e.Lamport, id.String()), en.Value)
		}
	}
}
