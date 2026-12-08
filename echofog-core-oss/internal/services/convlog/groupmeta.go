package convlog

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"
)

// The name and the description of a group (docs/protocol/v2/group-meta.md): a record of the group log,
// the last one in the order of the log counts, and only who may manage the group at its place writes
// it. Every receiver judges the limits and the right again.

// KindGroupMeta is the kind of a group meta record (body GroupMetaBody).
const KindGroupMeta uint32 = 15

// Limits of a group meta record (group-meta.md §2).
const (
	// MaxGroupName and MaxGroupDesc are counted in characters (code points).
	MaxGroupName = 64
	MaxGroupDesc = 256
	// MaxGroupMetaBody bounds the encoded body.
	MaxGroupMetaBody = 2048
)

// applyGen is the generation of the apply rules. A conversation whose views were computed by an older
// one is looked at again: an event of a kind that build did not know may be stored there.
// 1: group meta (kind 15). 3: group look (kind 17).
const applyGen uint32 = 3

// errStrippedMeta refuses a copy of a record without its body. The log has such copies for deleted
// messages only; anybody who has a record can make one (the signature covers the hash of the body), so
// it is not kept at all: kept, it would fill the author's sequence and the sync would not ask for the
// record again.
var errStrippedMeta = errors.New("convlog: a group meta record without its body")

// GroupMeta is the name and the description of a group as its log has them.
type GroupMeta struct {
	Name        string `json:"n"`
	Description string `json:"d,omitempty"`
	Reg         Reg    `json:"r"`
	// ID is the event of the record, hex: it decides between two records of one place.
	ID string `json:"i"`
}

// bidiControl reports the characters that reorder the text around them on screen: embeddings,
// overrides and isolates.
func bidiControl(r rune) bool {
	return r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069
}

// invisible are the code points a name cannot consist of alone: white space, joiners, direction
// marks, variation selectors, fillers and tags (group-meta.md §2). The list is part of the protocol
// and does not follow the Unicode tables of a build: every member must reach the same verdict.
var invisible = [][2]rune{
	{0x0020, 0x0020}, {0x00A0, 0x00A0}, {0x00AD, 0x00AD}, {0x034F, 0x034F}, {0x061C, 0x061C}, {0x115F, 0x1160},
	{0x1680, 0x1680}, {0x17B4, 0x17B5}, {0x180B, 0x180F}, {0x2000, 0x200F}, {0x2028, 0x202F}, {0x205F, 0x206F},
	{0x3000, 0x3000}, {0x3164, 0x3164}, {0xFE00, 0xFE0F}, {0xFEFF, 0xFEFF}, {0xFFA0, 0xFFA0}, {0x1D173, 0x1D17A},
	{0xE0000, 0xE0FFF},
}

// shows reports whether s has a code point that puts something on the screen.
func shows(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool {
		for _, in := range invisible {
			if r >= in[0] && r <= in[1] {
				return false
			}
		}
		return true
	}) >= 0
}

// lineSeparator reports U+2028 and U+2029: they break a line without being control characters.
func lineSeparator(r rune) bool { return r == 0x2028 || r == 0x2029 }

func metaText(s string, max int, lineFeeds bool) bool {
	if !utf8.ValidString(s) {
		return false
	}
	n := 0
	for _, r := range s {
		n++
		if n > max || bidiControl(r) || lineSeparator(r) || unicode.IsControl(r) && !(lineFeeds && r == '\n') {
			return false
		}
	}
	return true
}

// ValidGroupMeta says whether a name and a description are within the limits of a record. It does not
// depend on the time or on any setting: every member reaches the same verdict.
func ValidGroupMeta(name, description string) bool {
	return shows(name) && strings.TrimSpace(name) == name &&
		metaText(name, MaxGroupName, false) && metaText(description, MaxGroupDesc, true)
}

// supersedes says whether the record m counts rather than cur: the later one in the order of the log.
// An author who signs two events in one place (the same clock and number) gets the one with the smaller
// id, which is also the order a rebuild applies them in, so members agree whatever came first.
func (m GroupMeta) supersedes(cur GroupMeta) bool {
	if m.Reg.after(cur.Reg) {
		return true
	}
	return !cur.Reg.after(m.Reg) && m.ID < cur.ID
}

func (t *txn) applyGroupMeta(e *Event, id, author string, rights Rights) error {
	if t.c.Kind != KindGroup || !rights.Info {
		return ErrForbidden
	}
	var b GroupMetaBody
	if len(e.Body) > MaxGroupMetaBody || proto.Unmarshal(e.Body, &b) != nil || !ValidGroupMeta(b.Name, b.Description) {
		return ErrBadBody
	}
	next := GroupMeta{Name: b.Name, Description: b.Description, Reg: Reg{L: e.Lamport, A: author, N: hex.EncodeToString(e.Lane), S: e.Seq, TS: e.TsMs}, ID: id}
	if raw, ok := t.read(groupMetaKey(t.bc)); ok {
		var cur GroupMeta
		if json.Unmarshal(raw, &cur) == nil && !next.supersedes(cur) {
			return nil // an older record: the newer one stays
		}
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	t.put(groupMetaKey(t.bc), raw)
	t.info = true
	return nil
}

// upgrade computes the views of a group again, once, when they were written by a build that did not
// know a kind the log holds (group-meta.md §5).
func (l *Log) upgrade(c Conv) {
	l.mu.Lock()
	bc := l.bc(c.ID)
	if l.upgraded[bc] || !l.st.Exists(metaKey(bc)) {
		l.mu.Unlock()
		return
	}
	if l.upgraded == nil {
		l.upgraded = map[string]bool{}
	}
	l.upgraded[bc] = true
	var ch *Change
	if m := l.loadMeta(bc, c); m.Gen < applyGen {
		if l.holdsKind(bc, KindGroupMeta) || l.holdsKind(bc, KindMemberProfile) || l.holdsKind(bc, KindGroupLook) {
			ch, _ = l.rebuildLocked(c, bc)
		} else {
			m.Gen = applyGen
			_ = l.saveMeta(bc, m)
		}
	}
	l.mu.Unlock()
	if ch != nil {
		l.notify(ch)
	}
}

// holdsKind reports whether the log of a conversation stores an event of a kind.
func (l *Log) holdsKind(bc string, kind uint32) bool {
	entries, err := l.st.FindValues(bs(pfxEvent+bc+"/"), 0)
	if err != nil {
		return false
	}
	for _, en := range entries {
		var e Event
		if proto.Unmarshal(en.Value, &e) == nil && e.Kind == kind {
			return true
		}
	}
	return false
}

// GroupMeta is the name and the description the log of a group gives it; false: the log has none, and
// the ones of the genesis count.
func (l *Log) GroupMeta(c Conv) (GroupMeta, bool) {
	if c.Kind != KindGroup {
		return GroupMeta{}, false
	}
	l.upgrade(c)
	l.views.RLock()
	defer l.views.RUnlock()
	raw, err := l.st.Get(groupMetaKey(l.bc(c.ID)))
	var m GroupMeta
	if err != nil || json.Unmarshal(raw, &m) != nil || m.Name == "" {
		return GroupMeta{}, false
	}
	return m, true
}

// AppendGroupMeta writes a new name and description of a group.
func (l *Log) AppendGroupMeta(c Conv, name, description string) ([]byte, EventID, error) {
	if c.Kind != KindGroup || !ValidGroupMeta(name, description) {
		return nil, EventID{}, ErrBadBody
	}
	return l.Append(c, Draft{Kind: KindGroupMeta, Body: encodeBody(&GroupMetaBody{Name: name, Description: description})})
}
