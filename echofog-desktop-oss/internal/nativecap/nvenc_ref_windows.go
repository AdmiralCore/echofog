//go:build windows

package nativecap

import (
	"log/slog"
	"runtime"
	"time"
	"unsafe"
)

// Recovery without a keyframe on the NVIDIA encoder: nvEncInvalidateRefFrames takes a picture out
// of the references by the time it went in with, and the next frame is coded from what is left
// (refstate.go). Media Foundation's encoders have no such call.

// askRef turns recovery on when the stream asks for it and the driver can.
func (e *nvEncoder) askRef(want bool) { e.rfi.Store(want && e.queryRefSupport()) }

// queryRefSupport asks the driver whether it can leave reference pictures out; a failed question is
// a no.
func (e *nvEncoder) queryRefSupport() bool {
	q := newNvBuf(size_NV_ENC_CAPS_PARAM, ver_CAPS)
	q.u32(off_NV_ENC_CAPS_PARAM_capsToQuery, nvCapRefPicInvalidation)
	codec := nvGuidH264 // passed by value: on x64 as a pointer to a copy
	var val int32
	st := nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncGetEncodeCaps), uintptr(e.enc),
		uintptr(unsafe.Pointer(&codec)), q.addr(), uintptr(unsafe.Pointer(&val)))
	runtime.KeepAlive(q)
	return st == 0 && val > 0
}

// refRecovery reports whether the session can recover: the driver can, and the stream has layers,
// whose marks a viewer needs to ask; lowered to one it counts as none.
func (e *nvEncoder) refRecovery() bool { return e.rfi.Load() && e.layerCount() > 1 }

// invalidateRefs has the next picture refer to none newer than the one with the RTP timestamp
// after. false: it cannot, and the viewers need a keyframe. A call the driver refuses ends the
// session's recovery.
func (e *nvEncoder) invalidateRefs(after uint32, rtpOf func(time.Duration) uint32) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || !e.refRecovery() {
		return false
	}
	drop, base, ok := e.ref.plan(after, rtpOf, refWindow(e.dpb))
	if !ok {
		return false
	}
	for _, pts := range drop {
		// the time the frame went in with is its inputTimeStamp (encode)
		if st := nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncInvalidateRefFrames), uintptr(e.enc), uintptr(pts)); st != 0 {
			e.rfi.Store(false)
			slog.Warn("NVENC cannot drop reference pictures, keyframes are used instead", "err", e.nvErr("InvalidateRefFrames", st))
			return false
		}
	}
	e.ref.dropped(drop, base)
	return true
}

// refEncoder is an encoder that can recover without a keyframe.
type refEncoder interface {
	refRecovery() bool
	invalidateRefs(after uint32, rtpOf func(time.Duration) uint32) bool
}

// rtpOf is the RTP timestamp of the frame time pts.
func (s *Stream) rtpOf(pts time.Duration) uint32 { return s.tsAt + rtpTicks(pts) }

// RefRecovery reports whether the encoder in use can answer a viewer's ref_invalidate; the call
// announces it with the stream.
func (s *Stream) RefRecovery() bool {
	e, ok := s.cur().(refEncoder)
	return ok && e.refRecovery()
}

// InvalidateRefs has the next picture refer to none newer than the one with the RTP timestamp
// after, and marks it a recovery frame. false: the encoder cannot, and a keyframe is needed.
func (s *Stream) InvalidateRefs(after uint32) bool {
	e, ok := s.cur().(refEncoder)
	if !ok || !e.invalidateRefs(after, s.rtpOf) {
		return false
	}
	s.wantRec.Store(true) // a still picture goes at once, as for a keyframe
	return true
}
