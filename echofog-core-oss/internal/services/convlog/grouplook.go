package convlog

import (
	"encoding/hex"
	"encoding/json"

	"google.golang.org/protobuf/proto"
)

// The look of a group (docs/protocol/v2/group-look.md): a record of the group log that carries the bytes of a
// preset and the file of the group that holds its picture or video. The core never reads the preset: it keeps
// the size and the right, the screen parses it. The record is the whole value, the last one in the order of the
// log counts, and who may change the description of the group at its place writes it.

// KindGroupLook is the kind of a group look record (body GroupLookBody).
const KindGroupLook uint32 = 17

// Limits of a group look record (group-look.md §2).
const (
	// MaxGroupLookJSON bounds the preset. An event is at most MaxEventSize with its signature and its
	// header, so the preset has to stay well inside it.
	MaxGroupLookJSON = 32 << 10
	// MaxGroupLookBody bounds the encoded body.
	MaxGroupLookBody = MaxGroupLookJSON + 64
	// lookFidLen is the length of a file id.
	lookFidLen = 16
)

// GroupLook is the look of a group as its log has it.
type GroupLook struct {
	// Preset is what the member of the group publishes, unread by the core; never empty in a stored look.
	Preset []byte `json:"p"`
	// Fid is the file of the group (hex) that holds the picture or the video of the preset, or empty.
	Fid string `json:"f,omitempty"`
	Reg Reg    `json:"r"`
	// ID is the event of the record, hex: it decides between two records of one place.
	ID string `json:"i"`
}

// ValidGroupLook says whether a preset and a file id are within the limits of a record. An empty preset
// is allowed: it takes the look away. The limits do not depend on the time or on any setting.
func ValidGroupLook(preset, fid []byte) bool {
	return len(preset) <= MaxGroupLookJSON && (len(fid) == 0 || len(fid) == lookFidLen)
}

// supersedes says whether the record m counts rather than cur: the later one in the order of the log; two
// records of one place (the same clock and number) give the one with the smaller id.
func (m GroupLook) supersedes(cur GroupLook) bool {
	if m.Reg.after(cur.Reg) {
		return true
	}
	return !cur.Reg.after(m.Reg) && m.ID < cur.ID
}

func (t *txn) applyGroupLook(e *Event, id, author string, rights Rights) error {
	if t.c.Kind != KindGroup || !rights.Info {
		return ErrForbidden
	}
	var b GroupLookBody
	if len(e.Body) > MaxGroupLookBody || proto.Unmarshal(e.Body, &b) != nil || !ValidGroupLook(b.Preset, b.Fid) {
		return ErrBadBody
	}
	next := GroupLook{Preset: b.Preset, Fid: hex.EncodeToString(b.Fid), Reg: Reg{L: e.Lamport, A: author, N: hex.EncodeToString(e.Lane), S: e.Seq, TS: e.TsMs}, ID: id}
	if raw, ok := t.read(groupLookKey(t.bc)); ok {
		var cur GroupLook
		if json.Unmarshal(raw, &cur) == nil && !next.supersedes(cur) {
			return nil // an older record: the newer one stays
		}
	}
	// An empty preset is a record like any other: it takes the look away, and an older record cannot bring it back.
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	t.put(groupLookKey(t.bc), raw)
	t.look = true
	return nil
}

// GroupLook is the look the log of a group gives it; false: it has none (or the last record took it away).
func (l *Log) GroupLook(c Conv) (GroupLook, bool) {
	if c.Kind != KindGroup {
		return GroupLook{}, false
	}
	l.upgrade(c)
	l.views.RLock()
	defer l.views.RUnlock()
	raw, err := l.st.Get(groupLookKey(l.bc(c.ID)))
	var m GroupLook
	if err != nil || json.Unmarshal(raw, &m) != nil || len(m.Preset) == 0 {
		return GroupLook{}, false
	}
	return m, true
}

// AppendGroupLook writes a new look of a group: preset (empty: the look goes away) and the file fid (nil, or
// 16 bytes of a file of the group).
func (l *Log) AppendGroupLook(c Conv, preset, fid []byte) ([]byte, EventID, error) {
	if c.Kind != KindGroup || !ValidGroupLook(preset, fid) {
		return nil, EventID{}, ErrBadBody
	}
	return l.Append(c, Draft{Kind: KindGroupLook, Body: encodeBody(&GroupLookBody{Preset: preset, Fid: fid})})
}

// AppendSilentAttachment writes the message that carries the media of a group's look: an attachment with the
// service mark. The mark counts only when the author may publish the look (see applyMsg).
func (l *Log) AppendSilentAttachment(c Conv, channel string, a *Attachment, text string) ([]byte, EventID, error) {
	if c.Kind != KindGroup || checkAttachment(a) != nil || !validText(text) {
		return nil, EventID{}, ErrBadBody
	}
	if channel != "" && !validChannelID(channel) {
		return nil, EventID{}, ErrBadBody
	}
	return l.Append(c, Draft{Kind: KindMsg, Ext: extFor(channel),
		Body: encodeBody(&MsgBody{Text: text, Att: a, Silent: true})})
}
