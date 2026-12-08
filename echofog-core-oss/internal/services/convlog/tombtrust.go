package convlog

import (
	"encoding/binary"
	"hash"
	"strconv"
	"strings"
)

// Anybody who holds an event can cut its body off without breaking the signature, so a tombstone of a vote, a reaction
// or an edit is taken at its word only when what replaced it is held too: a later one of the same author on the same
// subject (or, for an edit, the deletion of the message). Until then its copy "lacks a body": the log asks peers again
// from just below it and its digest differs from a node that holds the full event (1031c).

// The unconfirmed tombstones remembered (one per author, kind and subject) are bounded per author, so one member's
// bare events cannot push out the marks of another, and per conversation, taken from whoever holds the most.
const (
	maxBarePerAuthor = 64
	maxBare          = 1024
)

func bareKey(writer string, kind uint32, target string) string {
	return writer + "/" + strconv.FormatUint(uint64(kind), 10) + "/" + target
}

// noteBare takes a tombstone in: nothing is remembered when what replaced it is held already.
func (t *txn) noteBare(e *Event, author string) {
	if e.Kind != KindEdit && e.Kind != KindPollVote && e.Kind != KindReact {
		return
	}
	target := hexRef(e.Target)
	v := t.view(target)
	writer := writerOf(e)
	switch e.Kind {
	case KindEdit:
		// the author's own deletion counts before its message has come
		_, mine := v.Deletes[author]
		slot, had := v.Edits[author]
		newer, ok := v.newestOf(writer, KindEdit, "", slot, had)
		if del, _ := v.deleted(); del || mine || ok && newer.S > e.Seq {
			return
		}
	case KindPollVote:
		slot, had := v.Votes[author]
		if newer, ok := v.newestOf(writer, KindPollVote, "", slot, had); ok && newer.S > e.Seq {
			return
		}
	case KindReact:
		// the emoji was in the body: any later reaction of this lane on the message counts as the replacement
		for _, by := range v.Reacts {
			if r, ok := by[author]; ok && r.A+r.N == writer && r.S > e.Seq {
				return
			}
		}
		for k, r := range v.Aside {
			if asideKind(k) == KindReact && r.A+r.N == writer && r.S > e.Seq {
				return
			}
		}
	}
	k := bareKey(writer, e.Kind, target)
	if _, ok := t.meta.Bare[k]; !ok && !t.meta.roomForBare(writer) {
		return
	}
	if t.meta.Bare == nil {
		t.meta.Bare = map[string]uint64{}
	}
	if e.Seq > t.meta.Bare[k] {
		t.meta.Bare[k] = e.Seq
	}
}

// roomForBare makes room for one more mark of writer. The bound is the author's, over all their lanes: five devices get
// no more marks than one. A mark is given up in the lane that holds the most, between its lowest and its newest: the
// lowest says from where to ask that lane again (everything above it comes with the answer), and the newest is the one
// a peer would hide. false: every author holds one mark and the conversation is full.
func (m *Meta) roomForBare(writer string) bool {
	author, _ := splitWriter(writer)
	count, lanes := map[string]int{}, map[string]int{}
	most, heavy := 0, ""
	for k := range m.Bare {
		w, _, _ := strings.Cut(k, "/")
		a, _ := splitWriter(w)
		lanes[w]++
		count[a]++
		if count[a] > most {
			most, heavy = count[a], a
		}
	}
	switch mine := count[author]; {
	case mine >= maxBarePerAuthor:
		heavy = author
	case len(m.Bare) < maxBare:
		return true
	case most <= 1 || most <= mine:
		if mine == 0 {
			return false
		}
		heavy = author
	}
	var lane string // the fullest lane of heavy; of equals the one that is asking, then the first by name
	for w, n := range lanes {
		if a, _ := splitWriter(w); a != heavy {
			continue
		}
		if n > lanes[lane] || n == lanes[lane] && lane != writer && (w == writer || w < lane) {
			lane = w
		}
	}
	var first, second string // the keys of the lane's highest and next highest numbers
	for k, seq := range m.Bare {
		if !strings.HasPrefix(k, lane+"/") {
			continue
		}
		switch {
		case first == "" || seq > m.Bare[first]:
			first, second = k, first
		case second == "" || seq > m.Bare[second]:
			second = k
		}
	}
	// the newest of another lane stays; of the one that is asking the newest is the mark that is coming
	if lane == writer || second == "" {
		delete(m.Bare, first)
	} else {
		delete(m.Bare, second)
	}
	return true
}

// confirmBare forgets the tombstones that the event e, held in full, has replaced.
func (t *txn) confirmBare(e *Event) {
	k := bareKey(writerOf(e), e.Kind, hexRef(e.Target))
	if s, ok := t.meta.Bare[k]; ok && e.Seq > s {
		delete(t.meta.Bare, k)
	}
}

// dropBare forgets the edit tombstones of author on a message they deleted themselves, whatever the lane.
func (t *txn) dropBare(author, target string) {
	suffix := "/" + strconv.FormatUint(uint64(KindEdit), 10) + "/" + target
	for k := range t.meta.Bare {
		if w, _, _ := strings.Cut(k, "/"); strings.HasSuffix(k, suffix) {
			if a, _ := splitWriter(w); a == author {
				delete(t.meta.Bare, k)
			}
		}
	}
}

// confirmDeleted forgets the edit tombstones of a message that is deleted.
func (t *txn) confirmDeleted(target string) {
	suffix := "/" + strconv.FormatUint(uint64(KindEdit), 10) + "/" + target
	for k := range t.meta.Bare {
		if strings.HasSuffix(k, suffix) {
			delete(t.meta.Bare, k)
		}
	}
}

// bareFloors is, per writer with unconfirmed tombstones, the number just below the oldest of them.
func (m *Meta) bareFloors() map[string]uint64 {
	var out map[string]uint64
	for k, seq := range m.Bare {
		author, _, _ := strings.Cut(k, "/")
		if out == nil {
			out = map[string]uint64{}
		}
		if cur, ok := out[author]; !ok || seq-1 < cur {
			out[author] = seq - 1
		}
	}
	return out
}

// haveSeq is what the log says it holds of an author when it asks for more.
func haveSeq(m *Meta, floors map[string]uint64, author string) uint64 {
	if f, ok := floors[author]; ok && f < m.VV[author] {
		return f
	}
	return m.VV[author]
}

func hashFloor(h hash.Hash, floors map[string]uint64, author string) {
	if f, ok := floors[author]; ok {
		h.Write([]byte{'?'})
		h.Write(binary.BigEndian.AppendUint64(nil, f))
	}
}
