//go:build windows

package nativecap

import "runtime"

// The temporal layers of a running encoder can be set from outside: the call lowers them to one
// while a single viewer watches on a direct path, where there is no relay that could leave layers
// out, and one layer codes a better picture at the same bitrate. NVENC changes the count through a
// reconfigure without a keyframe: the frames after it follow the new structure.

// layerSetter is an encoder that takes another count of temporal layers while it runs.
type layerSetter interface {
	setLayers(n int) bool
}

// SetTemporalLayers asks the running encoder, and every one the stream makes later, for n temporal
// layers; 0 asks for all the stream was made with. An encoder that cannot change them keeps them.
func (s *Stream) SetTemporalLayers(n int) {
	s.encMu.Lock()
	s.layersWanted.Store(int32(max(n, 0)))
	var took bool
	var count int
	if e := s.cur(); e != nil {
		if l, ok := e.(layerSetter); ok && l.setLayers(n) {
			took, count = true, e.layerCount()
		}
	}
	s.encMu.Unlock()
	if took {
		s.mu.Lock()
		s.st.TemporalLayers = count
		s.mu.Unlock()
	}
}

// applyLayers gives a new encoder the count the stream was asked for.
func (s *Stream) applyLayers(e frameEncoder) {
	if n := int(s.layersWanted.Load()); n > 0 {
		if l, ok := e.(layerSetter); ok {
			l.setLayers(n)
		}
	}
}

// layersConfig puts n temporal layers into the configuration of an encoder made with more than one;
// 0 or more than its level has means all of those. Temporal SVC stays on: switching its flag off
// in a reconfigure breaks the stream for the decoder.
func (e *nvEncoder) layersConfig(n int) bool {
	if e.layers < 2 {
		return false
	}
	all := e.layers
	if e.levelLayers > 0 {
		all = e.levelLayers
	}
	if n <= 0 || n > all {
		n = all
	}
	e.cfg.u32(off_NV_ENC_CONFIG_encodeCodecConfig+off_NV_ENC_CONFIG_H264_numTemporalLayers, uint32(n))
	return true
}

// setLayers changes the count of temporal layers of the running session.
func (e *nvEncoder) setLayers(n int) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	const off = off_NV_ENC_CONFIG_encodeCodecConfig + off_NV_ENC_CONFIG_H264_numTemporalLayers
	before := e.cfg.get32(off)
	if e.closed || !e.layersConfig(n) {
		return false
	}
	rp := newNvBuf(size_NV_ENC_RECONFIGURE_PARAMS, ver_RECONF)
	copy(rp[off_NV_ENC_RECONFIGURE_PARAMS_reInitEncodeParams:], e.initP)
	st := nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncReconfigureEncoder), uintptr(e.enc), rp.addr())
	runtime.KeepAlive(rp)
	if st != 0 {
		e.cfg.u32(off, before)
		return false
	}
	e.live.Store(int32(e.cfg.get32(off)))
	return true
}
