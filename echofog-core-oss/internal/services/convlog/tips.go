package convlog

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"sort"
	"strings"
)

// The tips of an author are the heads of their chains held (no held event of theirs names one as
// prev) and the gaps (hashes their events name as prev whose event is not held). Together they tell
// which events are held, whatever the numbers say (services.md §10). Each is a key of its own: a
// member can sign as many branches as they like, and an event must not cost more for the earlier
// ones.

const (
	tipHead = "h"
	tipGap  = "g"
	// maxMissing bounds the gaps of one author a Want asks to be filled.
	maxMissing = 32
	stateLen   = 16
)

func tipPrefix(bc string) string { return pfxTip + bc + "/" }

func tipKey(bc, kind string, h chainHash, ba string) []byte {
	return bs(tipPrefix(bc) + kind + "/" + hex.EncodeToString(h[:]) + "/" + ba)
}

// noteTips takes the event into its author's tips, with the event's other writes. Call before its
// link is stored.
func (l *Log) noteTips(t *txn, e *Event, author string) {
	h, prev := hashOf(e), prevOfEvent(e)
	ba := l.ba(author)
	// whoever named it before it came has no gap there any more
	if entries, err := l.st.FindValues(bs(tipPrefix(t.bc)+tipGap+"/"+hex.EncodeToString(h[:])+"/"), 0); err == nil {
		for _, en := range entries {
			t.del(en.Key)
		}
	}
	if !l.followed(t.bc, AuthorID(e), h) {
		t.put(tipKey(t.bc, tipHead, h, ba), []byte(author))
	}
	if prev == (chainHash{}) {
		return
	}
	t.del(tipKey(t.bc, tipHead, prev, ba))
	if !l.holds(t.bc, prev) {
		t.put(tipKey(t.bc, tipGap, prev, ba), []byte(author))
	}
}

// authorTips are one author's tips, each list in ascending order.
type authorTips struct{ heads, gaps []chainHash }

// state is the fingerprint of an author's tips; nil when there are none.
func (a *authorTips) state() []byte {
	if a == nil {
		return nil
	}
	h := sha256.New()
	for _, list := range [][]chainHash{a.heads, a.gaps} {
		for _, x := range list {
			h.Write(x[:])
		}
		h.Write([]byte{0})
	}
	return h.Sum(nil)[:stateLen]
}

// tips are the tips of every author of c (by peer id in hex). Call with l.mu held.
func (l *Log) tips(bc string) map[string]*authorTips {
	out := map[string]*authorTips{}
	prefix := tipPrefix(bc)
	entries, err := l.st.FindValues(bs(prefix), 0)
	if err != nil {
		return out
	}
	for _, en := range entries {
		kind, rest, ok := strings.Cut(string(en.Key[len(prefix):]), "/")
		x, _, ok2 := strings.Cut(rest, "/")
		b, err := hex.DecodeString(x)
		if !ok || !ok2 || err != nil || len(b) != hashLen {
			continue
		}
		a := out[string(en.Value)]
		if a == nil {
			a = &authorTips{}
			out[string(en.Value)] = a
		}
		if kind == tipHead {
			a.heads = append(a.heads, chainHash(b))
		} else {
			a.gaps = append(a.gaps, chainHash(b))
		}
	}
	for _, a := range out {
		for _, list := range [][]chainHash{a.heads, a.gaps} {
			sort.Slice(list, func(i, j int) bool { return bytes.Compare(list[i][:], list[j][:]) < 0 })
		}
	}
	return out
}

func hasGaps(tips map[string]*authorTips) bool {
	for _, a := range tips {
		if len(a.gaps) > 0 {
			return true
		}
	}
	return false
}

// authorsOf are those of whom an event is held, in ascending order.
func authorsOf(meta *Meta, tips map[string]*authorTips) []string {
	var out []string
	for a := range tips {
		out = append(out, a)
	}
	for a, n := range meta.VV {
		if n > 0 && tips[a] == nil {
			out = append(out, a)
		}
	}
	sort.Strings(out)
	return out
}

func digestOf(meta *Meta, tips map[string]*authorTips) []byte {
	h := sha256.New()
	floors := meta.bareFloors()
	for _, a := range authorsOf(meta, tips) {
		h.Write([]byte(a))
		h.Write(binary.BigEndian.AppendUint64(nil, meta.VV[a]))
		h.Write(tips[a].state())
		hashFloor(h, floors, a)
	}
	return h.Sum(nil)[:stateLen]
}

// digestLocked is Digest with l.mu held.
func (l *Log) digestLocked(c Conv, bc string) []byte {
	return digestOf(l.loadMeta(bc, c), l.tips(bc))
}

// Digest is a short fingerprint of what the log holds of c: two replicas with the same one hold the
// same events.
func (l *Log) Digest(c Conv) []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.digestLocked(c, l.bc(c.ID))
}
