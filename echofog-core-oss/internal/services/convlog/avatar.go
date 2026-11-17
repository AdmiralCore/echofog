package convlog

import (
	"errors"

	"github.com/echofog/echofog-core/pkg/api/types"
)

// Stub for the red commit of MSG-AVA-1 (docs/protocol/v2/avatars-live.md): the names exist, nothing works yet.

// KindAvatar is the kind of a pose record.
const KindAvatar uint32 = 12

// Limits of a pose set (avatars-live.md §2).
const (
	MaxAvatarPoses    = 6
	MaxPoseBytes      = 43008
	MaxAvatarSetBytes = 262144
	MaxPoseSide       = 512
	MaxAvatarEvents   = 64
)

// ErrBadAvatar reports a pose that breaks a limit.
var ErrBadAvatar = errors.New("convlog: bad avatar pose")

// AvatarSet is the poses of one member, by slot.
type AvatarSet struct {
	Poses [MaxAvatarPoses][]byte
}

// EncodeAvatarBody is the body of a pose event.
func EncodeAvatarBody(slot int, img []byte) []byte { return nil }

// DecodeAvatarBody reads a pose body.
func DecodeAvatarBody(b []byte) (int, []byte, error) { return 0, nil, nil }

// AppendAvatarPose sets (or, with no image, takes away) one pose of this account.
func (l *Log) AppendAvatarPose(c Conv, slot int, img []byte) ([]byte, EventID, error) {
	return nil, EventID{}, nil
}

// AvatarSet is the set a member has now.
func (l *Log) AvatarSet(c Conv, author types.PeerID) AvatarSet { return AvatarSet{} }
