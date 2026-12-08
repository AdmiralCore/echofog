package call

import (
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/media"
)

// Going back in a stream and clips (MSG-REWIND-1a): what the desktop and the mobile builds share.
// The buffer itself (manager_rewind.go) is desktop only; a phone has no bridge to replay to.

// Errors of going back in a stream and of clips.
var (
	// ErrNoWindow means nothing is kept of the stream: it was not received, or clips are banned.
	ErrNoWindow = errors.New("call: nothing is kept of that stream to go back to")
	// ErrClipsForbidden means the stream's owner banned clips: no copy is kept and none is given.
	ErrClipsForbidden = errors.New("call: clips of this stream are not allowed")
	// ErrRewindOff means going back is switched off for the stream: nothing is kept.
	ErrRewindOff = errors.New("call: going back is switched off for that stream")
	// ErrClipLength means the length asked for is not allowed (a clip is 1 to 30 seconds).
	ErrClipLength = errors.New("call: that length is not allowed (a clip is 1 to 30 seconds)")
)

const (
	// MaxClipSeconds is the longest clip.
	MaxClipSeconds = 30
	// DefaultClipMaxBytes bounds a clip's size (picture and sound): 30 s of 4K60 is about 130 MB.
	DefaultClipMaxBytes = 160 << 20
)

// rewindSink is where the replay goes: the playback tracks of the media bridge.
type rewindSink interface {
	PushRemoteVideo(pkt *media.MediaPacket) error
	PushRemoteStreamAudio(pkt *media.MediaPacket) error
	// Rebase makes the stream's tracks take the next packet as a new start: sequence numbers and
	// timestamps carry on from where they were.
	Rebase(streamID string)
}

// RewindStatus is what a viewer's UI shows of a stream's buffer.
type RewindStatus struct {
	Window  RewindWindow
	Rewound bool          // the tracks play from the buffer
	Behind  time.Duration // how far behind live they are
	Short   bool          // the window was shorter than what was asked
	Allowed bool          // clips are allowed
	Enabled bool          // going back is on
}

// RewindWindow says what a buffer holds.
type RewindWindow struct {
	Span   time.Duration // from the oldest group to now
	Bytes  int           // the memory held
	Budget int
	Groups int
}

// ClipInfo describes a clip that was written.
type ClipInfo struct {
	Duration      time.Duration
	VideoFrames   int
	AudioPackets  int
	DroppedFrames int // pictures left out after a hole in the stream
	Bytes         int // of picture and sound, before the container
}

// Clip is a clip written to a file.
type Clip struct {
	Path string
	Info ClipInfo
}
