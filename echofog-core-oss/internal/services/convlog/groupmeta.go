package convlog

import "errors"

// The name and the description of a group (docs/protocol/v2/group-meta.md).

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

// GroupMeta is the name and the description of a group as its log has them.
type GroupMeta struct {
	Name        string `json:"n"`
	Description string `json:"d,omitempty"`
	Reg         Reg    `json:"r"`
}

var errNoGroupMeta = errors.New("convlog: group meta is not built")

// ValidGroupMeta says whether a name and a description are within the limits of a record.
func ValidGroupMeta(name, description string) bool { return false }

// GroupMeta is the name and description the log of a group gives it; false: the log has none, and the
// ones of the genesis count.
func (l *Log) GroupMeta(c Conv) (GroupMeta, bool) { return GroupMeta{}, false }

// AppendGroupMeta writes a new name and description of a group.
func (l *Log) AppendGroupMeta(c Conv, name, description string) ([]byte, EventID, error) {
	return nil, EventID{}, errNoGroupMeta
}
