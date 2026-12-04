//go:build windows

package nativecap

import (
	"fmt"
	"time"
)

// resizer is an encoder whose running session can take another picture size and frame rate. resize says whether it
// did; it is asked only once everything the encoder held has come out of it.
type resizer interface {
	resize(w, h, fps, kbps, layers int) bool
}

// switchEncoder moves the stream's encoder to another level. The running session is reconfigured where the switch
// asks for that and the driver takes it; else it is closed and open makes a new one. remake makes the NV12 frames of
// the new size, while no encoder holds one. reused says the session was kept. Either way the next frame is asked to
// be a keyframe: a viewer needs the parameter sets of the new size.
func (s *Stream) switchEncoder(w, h, fps, kbps, layers int, remake func() error, open func() (frameEncoder, error)) (reused bool, err error) {
	old := s.cur()
	old.drain(200 * time.Millisecond)
	if r, ok := old.(resizer); ok && ladderSwitched() {
		s.encMu.Lock()
		reused = r.resize(w, h, fps, kbps, layers)
		s.encMu.Unlock()
	}
	if !reused {
		s.closeEncoder(old)
	}
	if err := remake(); err != nil {
		return reused, err
	}
	if !reused {
		e, err := open()
		if err != nil {
			return false, fmt.Errorf("encoder: %w", err)
		}
		s.encMu.Lock()
		s.enc.Store(&encRef{e})
		s.encMu.Unlock()
		s.noteEncodeMode(e)
	}
	s.encMu.Lock()
	e := s.cur()
	s.applyLayers(e)
	// a SetBitrate that came meanwhile may have gone to the old encoder
	if b := s.bitrate.Load(); b > 0 {
		e.setBitrate(uint32(min(b, 1<<31)))
	}
	s.encMu.Unlock()
	s.wantKey.Store(true)
	return reused, nil
}
