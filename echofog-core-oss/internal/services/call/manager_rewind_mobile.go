//go:build android || ios

package call

import (
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/media"
)

// On mobile there is no media bridge to replay a stream to, so nothing is buffered and the buffer's
// packages are not built: the same API answers that there is nothing to go back to.

type rewindConfig struct{}

func defaultRewindConfig() rewindConfig { return rewindConfig{} }

type rewindHub struct {
	mu          sync.Mutex // the sink changes when the bridge is rebuilt
	sink        rewindSink
	askKeyframe func(streamID string)
}

func newRewindHub(now func() time.Time, cfg rewindConfig) *rewindHub { return &rewindHub{} }

// packet lets every unit through to the playback tracks.
func (h *rewindHub) packet(audio bool, p *media.MediaPacket) (live bool, sink rewindSink) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return true, h.sink
}

// setSink gives the hub the tracks of a new bridge.
func (h *rewindHub) setSink(s rewindSink) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sink = s
}

func startupRewindCleanup(cfg rewindConfig) {}

func (h *rewindHub) forget(id string) {}
func (h *rewindHub) close()           {}

func (m *CallManager) RewindState(streamID string) RewindStatus { return RewindStatus{} }
func (m *CallManager) RewindStream(streamID string, back time.Duration) (RewindStatus, error) {
	return RewindStatus{}, ErrNoWindow
}
func (m *CallManager) ReturnToLive(streamID string) error             { return ErrNoWindow }
func (m *CallManager) SetClipsAllowed(streamID string, allowed bool)  {}
func (m *CallManager) SetRewindEnabled(streamID string, enabled bool) {}
func (m *CallManager) ExportClip(streamID string, last time.Duration) (Clip, error) {
	return Clip{}, ErrNoWindow
}
func (m *CallManager) SetClipGate(gate func() bool)                             {}
func (m *CallManager) ClipDir() string                                          { return "" }
func (m *CallManager) SetRewindBudget(n int)                                    {}
func (m *CallManager) SetClipMaxBytes(n int)                                    {}
func (m *CallManager) SetClipDir(dir string)                                    {}
func (m *CallManager) clipKeyframesLocked(room *ActiveRoomState, now time.Time) {}
