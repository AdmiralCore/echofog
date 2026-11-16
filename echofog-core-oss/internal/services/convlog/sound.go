package convlog

import "errors"

// The sound set of a group (MSG-SOUNDREACT-1, docs/protocol/v2/soundreact.md): records of kind sound that are not
// messages, each binding one reaction emoji to a short Ogg Opus file.

// KindSound is the kind of a sound set record.
const KindSound uint32 = 12

// Limits of the set.
const (
	MaxSoundBytes = 48 << 10
	MaxSoundMs    = 2000
	MaxSounds     = 24
	maxSoundSlots = 48
)

// ErrBadSound reports a sound the receiver does not take.
var ErrBadSound = errors.New("convlog: bad sound")

var errSoundNotYet = errors.New("convlog: sound: not implemented")

// Sound is one slot of a group's set.
type Sound struct {
	Emoji string
	Audio []byte
	DurMs int
}

// OggOpusDuration reads the length of an Ogg Opus file in milliseconds from its headers.
func OggOpusDuration(b []byte) (int, error) { return 0, errSoundNotYet }

// AppendSound sets (empty audio: takes away) the sound of a reaction emoji of a group.
func (l *Log) AppendSound(c Conv, emoji string, audio []byte) ([]byte, EventID, error) {
	return nil, EventID{}, errSoundNotYet
}

// SoundSet is the sounds of a group, in the order of their emoji.
func (l *Log) SoundSet(c Conv) []Sound { return nil }
