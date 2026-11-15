package call

import (
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/rewind"
)

// Errors of going back in a stream and of clips.
var (
	// ErrNoWindow means nothing is kept of the stream: it was not received, or clips are banned.
	ErrNoWindow = errors.New("call: nothing is kept of that stream to go back to")
	// ErrClipsForbidden means the stream's owner banned clips: no copy is kept and none is given.
	ErrClipsForbidden = errors.New("call: clips of this stream are not allowed")
	// ErrClipLength means the length asked for is not between 1 second and the longest clip.
	ErrClipLength = errors.New("call: a clip is at most 30 seconds")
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
	Window  rewind.Window
	Rewound bool          // the tracks play from the buffer
	Behind  time.Duration // how far behind live they are
	Short   bool          // the window was shorter than what was asked
	Allowed bool          // clips are allowed
}

// Clip is a clip written to a file.
type Clip struct {
	Path string
	Info rewind.ClipInfo
}

type rewindHub struct {
	sink        rewindSink
	askKeyframe func(streamID string)
	shut        bool
}

func (h *rewindHub) closed() bool { return h.shut }

func (m *CallManager) RewindState(streamID string) RewindStatus { return RewindStatus{} }
func (m *CallManager) RewindStream(streamID string, back time.Duration) (RewindStatus, error) {
	return RewindStatus{}, ErrNoWindow
}
func (m *CallManager) ReturnToLive(streamID string) error            { return ErrNoWindow }
func (m *CallManager) SetClipsAllowed(streamID string, allowed bool) {}
func (m *CallManager) ExportClip(streamID string, last time.Duration) (Clip, error) {
	return Clip{}, ErrNoWindow
}
func (m *CallManager) SetClipDir(dir string)                                    {}
func (m *CallManager) clipDir() string                                          { return "" }
func (m *CallManager) SetClipMaxBytes(n int)                                    {}
func (m *CallManager) SetRewindBudget(n int)                                    {}
func (m *CallManager) mediaKeyChangedLocked(room *ActiveRoomState)              {}
func (m *CallManager) clipKeyframesLocked(room *ActiveRoomState, now time.Time) {}
