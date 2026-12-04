//go:build windows

package nativecap

// resize reconfigures the running session to w x h at fps with a keyframe; false leaves the session as it was.
func (e *nvEncoder) resize(w, h, fps, kbps, layers int) bool { return false }
