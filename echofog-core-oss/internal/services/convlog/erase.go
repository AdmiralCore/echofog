package convlog

import (
	"encoding/binary"
	"time"
)

// A deletion by the author erases the body at once. A deletion of another's message (by a moderator) hides it at
// once and erases it only eraseAfter after this copy first took the deletion: if it turns out that the one who
// deleted had no right to (a removal that came late, after a split of the network), the rebuild shows the message
// again. A local rule of storage: nothing of it travels.
const eraseAfter = 7 * 24 * time.Hour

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
		until := now + eraseAfter.Milliseconds()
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
