//go:build windows

package nativecap

import "runtime"

// NV_ENC_RECONFIGURE_PARAMS keeps its two flags in a bit field right after the initialization parameters, which the
// header generator cannot take the offset of (the names stay out of those it checks).
const (
	reconfFlagsAt      = off_NV_ENC_RECONFIGURE_PARAMS_reInitEncodeParams + size_NV_ENC_INITIALIZE_PARAMS
	reconfResetEncoder = 1
	reconfForceIDR     = 2
)

// resize reconfigures the running session to w x h at fps and kbps, with the encoder reset and a keyframe next. It
// refuses (false, the session left as it was) a picture larger than the session was opened for, more temporal layers
// than it was made with, an encoder that still holds frames, or what the driver does not take. Every texture
// registered so far is let go: the caller makes new ones.
func (e *nvEncoder) resize(w, h, fps, kbps, layers int) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	layers = max(layers, 1)
	if e.closed || e.failed() != nil || w > e.maxW || h > e.maxH || layers > e.layers || len(e.free) != cap(e.free) {
		return false
	}
	for tex, r := range e.regs {
		nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncUnregisterResource), uintptr(e.enc), uintptr(r))
		delete(e.regs, tex)
	}
	// initP points into cfg: both are put back in place when the driver refuses
	wasInit, wasCfg, wasRate := append(nvBuf(nil), e.initP...), append(nvBuf(nil), e.cfg...), e.bitrate.Load()
	e.initP.u32(off_NV_ENC_INITIALIZE_PARAMS_encodeWidth, uint32(w))
	e.initP.u32(off_NV_ENC_INITIALIZE_PARAMS_encodeHeight, uint32(h))
	e.initP.u32(off_NV_ENC_INITIALIZE_PARAMS_darWidth, uint32(w))
	e.initP.u32(off_NV_ENC_INITIALIZE_PARAMS_darHeight, uint32(h))
	e.initP.u32(off_NV_ENC_INITIALIZE_PARAMS_frameRateNum, uint32(fps))
	e.setRate(uint64(kbps) * 1000)
	if e.layers > 1 {
		e.cfg.u32(off_NV_ENC_CONFIG_encodeCodecConfig+off_NV_ENC_CONFIG_H264_numTemporalLayers, uint32(layers))
	}
	rp := newNvBuf(size_NV_ENC_RECONFIGURE_PARAMS, ver_RECONF)
	copy(rp[off_NV_ENC_RECONFIGURE_PARAMS_reInitEncodeParams:], e.initP)
	rp.u32(reconfFlagsAt, reconfResetEncoder|reconfForceIDR)
	st := nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncReconfigureEncoder), uintptr(e.enc), rp.addr())
	runtime.KeepAlive(rp)
	runtime.KeepAlive(e.cfg) // initP points into it
	if st != 0 {
		copy(e.initP, wasInit)
		copy(e.cfg, wasCfg)
		e.bitrate.Store(wasRate)
		return false
	}
	e.width, e.height, e.fps = w, h, fps
	e.levelLayers = layers
	if e.layers > 1 {
		e.live.Store(int32(layers))
	}
	e.bitrate.Store(uint64(kbps) * 1000)
	return true
}
