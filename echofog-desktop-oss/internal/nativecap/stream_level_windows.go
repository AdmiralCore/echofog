//go:build windows

package nativecap

import (
	"fmt"
	"time"
)

// switchEncoder moves the stream's encoder to another level: the old one lets out what it holds, so the frames keep
// their order, and is closed; remake makes the NV12 frames of the new level while no encoder holds one; open makes
// the new one. The next frame is asked to be a keyframe: a viewer needs the parameter sets of the new size.
//
// The size is not changed through a reconfigure of the running NVENC session: in the live stream the driver then
// refused the first picture of the new size ("resolution changes not supported on non IDR picture type").
func (s *Stream) switchEncoder(remake func() error, open func() (frameEncoder, error)) error {
	old := s.cur()
	old.drain(200 * time.Millisecond)
	s.closeEncoder(old)
	if err := remake(); err != nil {
		return err
	}
	e, err := open()
	if err != nil {
		return fmt.Errorf("encoder: %w", err)
	}
	s.encMu.Lock()
	s.enc.Store(&encRef{e})
	s.encMu.Unlock()
	s.noteEncodeMode(e)
	s.encMu.Lock()
	s.applyLayers(e)
	// a SetBitrate that came while the encoder was being made went to the old one
	if b := s.bitrate.Load(); b > 0 {
		e.setBitrate(uint32(min(b, 1<<31)))
	}
	s.encMu.Unlock()
	s.wantKey.Store(true)
	return nil
}
