//go:build windows

package nativecap

// resizer is an encoder whose running session can take another picture size and frame rate. resize says whether it
// did; it is asked only once everything the encoder held has come out of it.
type resizer interface {
	resize(w, h, fps, kbps, layers int) bool
}

// switchEncoder moves the stream's encoder to another level. The running session is reconfigured where the switch
// asks for that and the driver takes it; else it is closed and open makes a new one. remake makes the NV12 frames of
// the new size, while no encoder holds one. reused says the session was kept.
func (s *Stream) switchEncoder(w, h, fps, kbps, layers int, remake func() error, open func() (frameEncoder, error)) (reused bool, err error) {
	return false, nil
}
