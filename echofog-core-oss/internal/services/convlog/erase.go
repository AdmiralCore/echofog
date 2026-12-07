package convlog

import (
	"encoding/binary"
	"encoding/json"
	"time"

	"google.golang.org/protobuf/proto"
)

// A deletion by the author erases the body at once. A deletion of another's message (by a moderator) hides it at
// once and erases it eraseAfter after the date of the deletion (one dated ahead counts from when this copy took it),
// but not sooner than eraseNotBefore after this copy took it (a long split, a date set back):
// if it turns out that the one who deleted had no right to (a removal that came late, after a split of the
// network), the rebuild shows the message again. A hidden body is handed to nobody (shareable).
const (
	eraseAfter     = 7 * 24 * time.Hour
	eraseNotBefore = 24 * time.Hour
)

// holdKey keeps, per deleted message and moderator, until when the body stays (unix ms). It outlives rebuilds.
func holdKey(bc, id, by string) []byte { return bs(pfxHold + bc + "/" + id + "/" + by) }

// erasable reports whether the body of the deleted message target goes now; when it stays, the conversation is
// marked to be looked at again at the end of the term.
func (t *txn) erasable(target string, v *View) bool {
	if _, own := v.Deletes[v.Author]; own {
		return true
	}
	now := t.l.now().UnixMilli()
	var due int64
	for by, r := range v.Deletes {
		if !r.Mod {
			continue
		}
		k := holdKey(t.bc, target, by)
		until := max(min(r.TS, now)+eraseAfter.Milliseconds(), now+eraseNotBefore.Milliseconds())
		if raw, err := t.l.st.Get(k); err == nil && len(raw) == 8 {
			until = int64(binary.BigEndian.Uint64(raw))
		} else {
			t.put(k, binary.BigEndian.AppendUint64(nil, uint64(until)))
		}
		if due == 0 || until < due {
			due = until
		}
	}
	if due == 0 || now >= due {
		return due != 0
	}
	if t.meta.EraseDue == 0 || due < t.meta.EraseDue {
		t.meta.EraseDue = due
		t.l.eraseAt.Store(t.bc, due)
	}
	return false
}

// shareable is what a stored event is handed on as: a message or an edit of a deleted message goes without its
// body, also while this copy still keeps it. Call with l.mu held.
func (l *Log) shareable(bc string, raw []byte) []byte {
	var e Event
	if proto.Unmarshal(raw, &e) != nil || (e.Kind != KindMsg && e.Kind != KindEdit) || Stripped(&e) {
		return raw
	}
	target := idOf(&e).String()
	if e.Kind == KindEdit {
		target = hexRef(e.Target)
	}
	k := viewKey(bc, target)
	if !l.st.Exists(k) {
		return raw
	}
	var v View
	if b, err := l.st.Get(k); err != nil || json.Unmarshal(b, &v) != nil {
		return raw
	}
	if del, _ := v.deleted(); !del {
		return raw
	}
	out, err := Encode(Strip(&e))
	if err != nil {
		return raw
	}
	return out
}

// Shareable is shareable for an event that is passed on as it came.
func (l *Log) Shareable(c Conv, raw []byte) []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.shareable(l.bc(c.ID), raw)
}

// eraseDue erases the bodies whose term is past (a read, an event or a sync finds them).
func (l *Log) eraseDue(c Conv) {
	bc := l.bc(c.ID)
	due, ok := l.eraseAt.Load(bc)
	if !ok {
		l.mu.Lock()
		var d int64
		if l.st.Exists(metaKey(bc)) {
			d = l.loadMeta(bc, c).EraseDue
		}
		due, _ = l.eraseAt.LoadOrStore(bc, d)
		l.mu.Unlock()
	}
	if d := due.(int64); d == 0 || l.now().UnixMilli() < d || (c.Kind == KindGroup && l.groupRules() == nil) {
		return
	}
	l.mu.Lock()
	l.eraseAt.Delete(bc) // the rebuild notes again what still waits
	ch, _ := l.rebuildLocked(c, bc)
	l.mu.Unlock()
	l.notify(ch)
}
