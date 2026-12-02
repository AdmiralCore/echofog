package convlog

// The look of a group (docs/protocol/v2/group-look.md): a record of the group log that carries the bytes of a
// preset the core never reads, and the file of the group that holds its picture or video. Stub: the rules come
// with the next commit.

// KindGroupLook is the kind of a group look record (body GroupLookBody).
const KindGroupLook uint32 = 17

// MaxGroupLookJSON bounds the preset in a record.
const MaxGroupLookJSON = 32 << 10

// GroupLook is the look of a group as its log has it.
type GroupLook struct {
	Preset []byte `json:"p"`
	Fid    string `json:"f,omitempty"`
	Reg    Reg    `json:"r"`
	ID     string `json:"i"`
}

// GroupLook is the look the log of a group gives it; false: none.
func (l *Log) GroupLook(c Conv) (GroupLook, bool) { return GroupLook{}, false }

// AppendGroupLook writes a new look of a group: preset (may be empty: no look) and the file fid (nil or 16 bytes).
func (l *Log) AppendGroupLook(c Conv, preset, fid []byte) ([]byte, EventID, error) {
	return nil, EventID{}, ErrBadBody
}
