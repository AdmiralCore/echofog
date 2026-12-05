//go:build windows

package nativecap

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The NVIDIA encoder called directly (nvEncodeAPI64.dll, which the graphics driver brings) instead of
// through Media Foundation. The frames stay on the GPU: the stream's NV12 textures are registered with the
// encoder once and mapped for each frame. Input goes in from the stream's goroutine, the bitstream comes
// out on a goroutine of its own, so several frames are in flight at once: the encoder is kept busy, which
// is also what makes the driver hold the card's clocks up (STREAM-LOAD-1, F6, the same load OBS makes).
//
// The structures are filled as byte buffers at the offsets nvenc_gen_windows.go lists, which came from the
// vendor header: nothing here depends on a C compiler or on struct layout rules.

var (
	modNvEnc                  = windows.NewLazySystemDLL("nvEncodeAPI64.dll")
	procNvEncCreateInstance   = modNvEnc.NewProc("NvEncodeAPICreateInstance")
	procNvEncMaxSupportedVers = modNvEnc.NewProc("NvEncodeAPIGetMaxSupportedVersion")
)

const (
	nvInfiniteGOP     = 0xffffffff
	nvRateCBR         = 2
	nvTuningLowLat    = 2
	nvBufferNV12      = 1
	nvPicStructFrame  = 1
	nvPicTypeIDR      = 3
	nvPicFlagEOS      = 8
	nvVUIBT709        = 1
	nvOutputBuffers   = 6 // frames that may be in the encoder at once
	nvBitstreamBuffer = 0
)

// nvBuf is a vendor structure as bytes. addr() gives its address as a plain number, which does not keep
// the bytes alive: the caller holds the buffer with runtime.KeepAlive until the call that reads it is over.
type nvBuf []byte

func newNvBuf(size int, version uint32) nvBuf {
	b := make(nvBuf, size)
	b.u32(0, version)
	return b
}
func (b nvBuf) u32(off int, v uint32)         { *(*uint32)(unsafe.Pointer(&b[off])) = v }
func (b nvBuf) get32(off int) uint32          { return *(*uint32)(unsafe.Pointer(&b[off])) }
func (b nvBuf) or32(off int, bits uint32)     { b.u32(off, b.get32(off)|bits) }
func (b nvBuf) ptr(off int, p unsafe.Pointer) { *(*unsafe.Pointer)(unsafe.Pointer(&b[off])) = p }
func (b nvBuf) getPtr(off int) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&b[off])) }
func (b nvBuf) u64(off int, v uint64)         { *(*uint64)(unsafe.Pointer(&b[off])) = v }
func (b nvBuf) guid(off int, g [16]byte)      { copy(b[off:off+16], g[:]) }
func (b nvBuf) addr() uintptr                 { return uintptr(unsafe.Pointer(&b[0])) }

// nvCall calls a function of the encoder's table and returns its NVENCSTATUS (0: success).
//
//go:uintptrescapes
func nvCall(fn uintptr, args ...uintptr) uint32 {
	r, _, _ := syscall.SyscallN(fn, args...)
	return uint32(r)
}

// nvCall64 is nvCall for a function that returns a pointer.
//
//go:uintptrescapes
func nvCall64(fn uintptr, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(fn, args...)
	return r
}

type nvJob struct {
	bs, mapped unsafe.Pointer
	pts        time.Duration
	at         time.Time
	depth      int     // frames inside right after this one went in
	rec        recMark // the mark of a frame coded after reference pictures were dropped
}

// nvEncoder is one NVENC session on the stream's device.
type nvEncoder struct {
	name          string
	width, height int
	fps           int
	layers        int
	live          atomic.Int32 // the count set while the session runs, 0: layers (layers_set_windows.go)

	rfi atomic.Bool // the driver leaves reference pictures out when asked (nvenc_ref_windows.go)
	dpb int         // pictures its buffer holds
	ref refState    // under mu

	fnList nvBuf
	enc    unsafe.Pointer
	initP  nvBuf // the initialization parameters (kept for reconfiguring)
	cfg    nvBuf // the encoder configuration initP points to

	mu   sync.Mutex // the calls that change the session: register, map, encode, reconfigure
	regs map[unsafe.Pointer]unsafe.Pointer
	bufs []unsafe.Pointer
	free chan unsafe.Pointer
	jobs chan nvJob

	asked   chan struct{}
	bitrate atomic.Uint64
	out     func(encodedFrame)
	done    chan struct{}
	err     atomic.Pointer[error]
	closed  bool
	started bool

	async     bool                              // asynchronous encoding: a completion event per output buffer (CAPTURE-FIX-3b)
	events    map[unsafe.Pointer]windows.Handle // the completion event of each output buffer
	asyncNote string                            // "asynchronous", or why the session is synchronous
	stopping  atomic.Bool                       // set when close starts: the output side stops waiting for events (CAPTURE-FIX-3c)
}

func (e *nvEncoder) fn(off int) uintptr { return *(*uintptr)(unsafe.Pointer(&e.fnList[off])) }

// nvErr turns a status into an error with the driver's own text.
func (e *nvEncoder) nvErr(op string, st uint32) error {
	if st == 0 {
		return nil
	}
	msg := ""
	if e.enc != nil && e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncGetLastErrorString) != 0 {
		if p := nvCall64(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncGetLastErrorString), uintptr(e.enc)); p != 0 {
			msg = windows.BytePtrToString((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&p))))
		}
	}
	return fmt.Errorf("NVENC %s: status %d %s", op, st, msg)
}

// nvidiaVendor is the PCI vendor id of NVIDIA.
const nvidiaVendor = 0x10de

// nvencWanted says whether the direct NVENC path is tried first on a NVIDIA card: it is, unless
// ECHOFOG_ENCODER=mft says to use Media Foundation.
func nvencWanted() bool { return os.Getenv("ECHOFOG_ENCODER") != "mft" }

// newNvEncoder opens an NVENC H.264 session on d's adapter, a NVIDIA one, for textures of width x height.
func newNvEncoderMode(d *device, width, height, fps, bitrateKbps, layers int, out func(encodedFrame), async bool) (*nvEncoder, error) {
	if d.adapterVendor != 0x10de {
		return nil, errors.New("not a NVIDIA adapter")
	}
	if err := modNvEnc.Load(); err != nil {
		return nil, err
	}
	var maxVer uint32
	if st := nvCall(procNvEncMaxSupportedVers.Addr(), uintptr(unsafe.Pointer(&maxVer))); st != 0 {
		return nil, fmt.Errorf("NVENC version query: status %d", st)
	}
	if want := uint32(nvAPIVersion&0xff)<<4 | uint32(nvAPIVersion>>24)&0xf; maxVer < want {
		return nil, fmt.Errorf("NVENC driver is older (%#x) than the API used (%#x)", maxVer, want)
	}
	e := &nvEncoder{name: "NVIDIA NVENC (direct)", width: width, height: height, fps: fps, layers: 1,
		regs: map[unsafe.Pointer]unsafe.Pointer{}, free: make(chan unsafe.Pointer, nvOutputBuffers),
		jobs: make(chan nvJob, nvOutputBuffers), asked: make(chan struct{}, 1), done: make(chan struct{}), out: out}
	e.fnList = newNvBuf(size_NV_ENCODE_API_FUNCTION_LIST, ver_FUNCLIST)
	if st := nvCall(procNvEncCreateInstance.Addr(), e.fnList.addr()); st != 0 {
		return nil, fmt.Errorf("NvEncodeAPICreateInstance: status %d", st)
	}
	fail := func(err error) (*nvEncoder, error) { e.close(); return nil, err }

	open := newNvBuf(size_NV_ENC_OPEN_ENCODE_SESSION_EX_PARAMS, ver_OPEN)
	open.u32(off_NV_ENC_OPEN_ENCODE_SESSION_EX_PARAMS_deviceType, 0) // DirectX
	open.ptr(off_NV_ENC_OPEN_ENCODE_SESSION_EX_PARAMS_device, d.dev)
	open.u32(off_NV_ENC_OPEN_ENCODE_SESSION_EX_PARAMS_apiVersion, nvAPIVersion)
	st := nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncOpenEncodeSessionEx), open.addr(), uintptr(unsafe.Pointer(&e.enc)))
	runtime.KeepAlive(open)
	if st != 0 {
		return fail(e.nvErr("OpenEncodeSessionEx", st))
	}

	// P4 with the low-latency tuning: the lighter presets (P1-P3) leave the encoder idle enough for the
	// driver to drop the card's clocks to 400-900 MHz in episodes, where 2K at 144 fps no longer fits a frame
	// time (STREAM-LOAD-1, F6); P4 keeps the card in P0 and still takes 5.6 ms a 2560x1440 frame, while P5
	// does not keep up with 144 fps (109). The encoder is pipelined, so the frame time is not the budget.
	preset := nvGuidP4
	switch os.Getenv("ECHOFOG_NV_PRESET") {
	case "p1":
		preset = nvGuidP1
	case "p2":
		preset = nvGuidP2
	case "p3":
		preset = nvGuidP3
	case "p5":
		preset = nvGuidP5
	case "p6":
		preset = nvGuidP6
	case "p7":
		preset = nvGuidP7
	}
	pc := newNvBuf(size_NV_ENC_PRESET_CONFIG, ver_PRESET)
	pc.u32(off_NV_ENC_PRESET_CONFIG_presetCfg+off_NV_ENC_CONFIG_version, ver_CONFIG)
	codec, pr := nvGuidH264, preset
	st = nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncGetEncodePresetConfigEx), uintptr(e.enc),
		uintptr(unsafe.Pointer(&codec)), uintptr(unsafe.Pointer(&pr)), nvTuningLowLat, pc.addr())
	runtime.KeepAlive(pc)
	if st != 0 {
		return fail(e.nvErr("GetEncodePresetConfigEx", st))
	}
	e.cfg = make(nvBuf, size_NV_ENC_CONFIG)
	copy(e.cfg, pc[off_NV_ENC_PRESET_CONFIG_presetCfg:off_NV_ENC_PRESET_CONFIG_presetCfg+size_NV_ENC_CONFIG])
	e.cfg.u32(off_NV_ENC_CONFIG_version, ver_CONFIG)
	e.dpb = dpbFrames(width, height)
	e.rfi.Store(e.queryRefSupport())
	e.layers = e.configure(layers, bitrateKbps)

	e.initP = newNvBuf(size_NV_ENC_INITIALIZE_PARAMS, ver_INIT)
	e.initP.guid(off_NV_ENC_INITIALIZE_PARAMS_encodeGUID, nvGuidH264)
	e.initP.guid(off_NV_ENC_INITIALIZE_PARAMS_presetGUID, preset)
	e.initP.u32(off_NV_ENC_INITIALIZE_PARAMS_encodeWidth, uint32(width))
	e.initP.u32(off_NV_ENC_INITIALIZE_PARAMS_encodeHeight, uint32(height))
	e.initP.u32(off_NV_ENC_INITIALIZE_PARAMS_darWidth, uint32(width))
	e.initP.u32(off_NV_ENC_INITIALIZE_PARAMS_darHeight, uint32(height))
	e.initP.u32(off_NV_ENC_INITIALIZE_PARAMS_frameRateNum, uint32(fps))
	e.initP.u32(off_NV_ENC_INITIALIZE_PARAMS_frameRateDen, 1)
	asyncFlag := uint32(0)
	if async {
		asyncFlag = 1
	}
	e.initP.u32(off_NV_ENC_INITIALIZE_PARAMS_enableEncodeAsync, asyncFlag)
	e.async = async
	e.events = map[unsafe.Pointer]windows.Handle{}
	e.initP.u32(off_NV_ENC_INITIALIZE_PARAMS_enablePTD, 1)
	e.initP.ptr(off_NV_ENC_INITIALIZE_PARAMS_encodeConfig, unsafe.Pointer(&e.cfg[0]))
	e.initP.u32(off_NV_ENC_INITIALIZE_PARAMS_maxEncodeWidth, uint32(width))
	e.initP.u32(off_NV_ENC_INITIALIZE_PARAMS_maxEncodeHeight, uint32(height))
	e.initP.u32(off_NV_ENC_INITIALIZE_PARAMS_tuningInfo, nvTuningLowLat)
	st = nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncInitializeEncoder), uintptr(e.enc), e.initP.addr())
	runtime.KeepAlive(e.initP)
	runtime.KeepAlive(e.cfg) // initP points into it
	if st != 0 {
		return fail(e.nvErr("InitializeEncoder", st))
	}

	for i := 0; i < nvOutputBuffers; i++ {
		cb := newNvBuf(size_NV_ENC_CREATE_BITSTREAM_BUFFER, ver_CREATEBS)
		st := nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncCreateBitstreamBuffer), uintptr(e.enc), cb.addr())
		runtime.KeepAlive(cb)
		if st != 0 {
			return fail(e.nvErr("CreateBitstreamBuffer", st))
		}
		bs := cb.getPtr(off_NV_ENC_CREATE_BITSTREAM_BUFFER_bitstreamBuffer)
		e.bufs = append(e.bufs, bs)
		e.free <- bs
	}
	if async {
		if err := e.registerCompletionEvents(); err != nil {
			return fail(err)
		}
	}
	e.bitrate.Store(uint64(bitrateKbps) * 1000)
	e.started = true
	go e.outputLoop()
	return e, nil
}

// configure puts what the stream needs into the preset's configuration and returns the temporal layers
// it asked for: low delay, CBR with a small buffer, no B-frames, keyframes only when asked, parameter
// sets with every keyframe, BT.709 limited range said in the stream, temporal SVC with prefix units
// (layers.go reads those).
func (e *nvEncoder) configure(layers, kbps int) int {
	c := e.cfg
	c.u32(off_NV_ENC_CONFIG_gopLength, nvInfiniteGOP)
	c.u32(off_NV_ENC_CONFIG_frameIntervalP, 1)
	c.guid(off_NV_ENC_CONFIG_profileGUID, nvGuidProfileHigh)
	e.setRate(uint64(kbps) * 1000)
	rc := off_NV_ENC_CONFIG_rcParams
	c.u32(rc+off_NV_ENC_RC_PARAMS_multiPass, uint32(nvTune.multiPass))
	if nvTune.keyScale > 0 {
		c[rc+off_NV_ENC_RC_PARAMS_lowDelayKeyFrameScale] = byte(nvTune.keyScale)
	}
	// zero reorder delay on; automatic non-reference P-frames off (the layers are made on purpose)
	bits := c.get32(rc + off_NV_ENC_RC_PARAMS_vbvInitialDelay + 4)
	bits |= bits_RC_zeroReorderDelay
	bits &^= bits_RC_enableNonRefP | bits_RC_enableLookahead
	bits = nvTune.apply(bits)
	if nvTune.minQP > 0 {
		bits |= bits_RC_enableMinQP
		for i := 0; i < 3; i++ { // P, B, intra
			c.u32(rc+off_RC_minQP+4*i, uint32(nvTune.minQP))
		}
	}
	c.u32(rc+off_NV_ENC_RC_PARAMS_vbvInitialDelay+4, bits)

	h := off_NV_ENC_CONFIG_encodeCodecConfig
	c.u32(h+off_NV_ENC_CONFIG_H264_level, 0)
	c.u32(h+off_NV_ENC_CONFIG_H264_idrPeriod, nvInfiniteGOP)
	c.u32(h+off_NV_ENC_CONFIG_H264_entropyCodingMode, 1) // CABAC
	flags := c.get32(h)
	flags |= bits_H264_repeatSPSPPS
	flags &^= bits_H264_disableSVCPrefixNalu
	if layers > 1 {
		flags |= bits_H264_enableTemporalSVC
		c.u32(h+off_NV_ENC_CONFIG_H264_numTemporalLayers, uint32(layers))
		c.u32(h+off_NV_ENC_CONFIG_H264_maxTemporalLayers, uint32(layers))
		refs := 4
		if e.rfi.Load() {
			// a buffer to go back into, one reference a picture: what recovery needs (nvenc_ref_windows.go)
			refs = e.dpb
			c.u32(h+off_NV_ENC_CONFIG_H264_numRefL0, 1)
		}
		c.u32(h+off_NV_ENC_CONFIG_H264_maxNumRefFrames, uint32(refs))
	} else {
		flags &^= bits_H264_enableTemporalSVC
	}
	c.u32(h, flags)
	v := h + off_NV_ENC_CONFIG_H264_h264VUIParameters
	c.u32(v+off_NV_ENC_CONFIG_H264_VUI_PARAMETERS_videoSignalTypePresentFlag, 1)
	c.u32(v+off_NV_ENC_CONFIG_H264_VUI_PARAMETERS_videoFormat, 5) // unspecified
	c.u32(v+off_NV_ENC_CONFIG_H264_VUI_PARAMETERS_videoFullRangeFlag, 0)
	c.u32(v+off_NV_ENC_CONFIG_H264_VUI_PARAMETERS_colourDescriptionPresentFlag, 1)
	c.u32(v+off_NV_ENC_CONFIG_H264_VUI_PARAMETERS_colourPrimaries, nvVUIBT709)
	c.u32(v+off_NV_ENC_CONFIG_H264_VUI_PARAMETERS_transferCharacteristics, nvVUIBT709)
	c.u32(v+off_NV_ENC_CONFIG_H264_VUI_PARAMETERS_colourMatrix, nvVUIBT709)
	return max(layers, 1)
}

// setRate puts a bitrate into the configuration: CBR, the buffer a rateBuffer long.
func (e *nvEncoder) setRate(bps uint64) {
	rc := off_NV_ENC_CONFIG_rcParams
	buf := uint32(bufferBits(bps))
	e.cfg.u32(rc+off_NV_ENC_RC_PARAMS_rateControlMode, nvRateCBR)
	e.cfg.u32(rc+off_NV_ENC_RC_PARAMS_averageBitRate, uint32(bps))
	e.cfg.u32(rc+off_NV_ENC_RC_PARAMS_maxBitRate, uint32(bps))
	e.cfg.u32(rc+off_NV_ENC_RC_PARAMS_vbvBufferSize, buf)
	e.cfg.u32(rc+off_NV_ENC_RC_PARAMS_vbvInitialDelay, buf)
}

// register gives the encoder a texture to read from (once per texture; e.mu held).
func (e *nvEncoder) register(tex unsafe.Pointer) (unsafe.Pointer, error) {
	if r, ok := e.regs[tex]; ok {
		return r, nil
	}
	desc := textureDesc(tex)
	rr := newNvBuf(size_NV_ENC_REGISTER_RESOURCE, ver_REGISTER)
	rr.u32(off_NV_ENC_REGISTER_RESOURCE_resourceType, 0) // DirectX
	rr.u32(off_NV_ENC_REGISTER_RESOURCE_width, desc.Width)
	rr.u32(off_NV_ENC_REGISTER_RESOURCE_height, desc.Height)
	rr.ptr(off_NV_ENC_REGISTER_RESOURCE_resourceToRegister, tex)
	rr.u32(off_NV_ENC_REGISTER_RESOURCE_bufferFormat, nvBufferNV12)
	rr.u32(off_NV_ENC_REGISTER_RESOURCE_bufferUsage, 0) // input image
	st := nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncRegisterResource), uintptr(e.enc), rr.addr())
	runtime.KeepAlive(rr)
	if st != 0 {
		return nil, e.nvErr("RegisterResource", st)
	}
	r := rr.getPtr(off_NV_ENC_REGISTER_RESOURCE_registeredResource)
	e.regs[tex] = r
	return r, nil
}

func (e *nvEncoder) ready() bool                { return len(e.free) > 0 && e.err.Load() == nil }
func (e *nvEncoder) askedChan() <-chan struct{} { return e.asked }
func (e *nvEncoder) rateBps() uint64            { return e.bitrate.Load() }
func (e *nvEncoder) label() string              { return e.name }
func (e *nvEncoder) layerCount() int {
	if n := e.live.Load(); n > 0 {
		return int(n)
	}
	return e.layers
}

func (e *nvEncoder) fail(err error) { e.err.CompareAndSwap(nil, &err) }
func (e *nvEncoder) failed() error {
	if p := e.err.Load(); p != nil {
		return *p
	}
	return nil
}

// encode hands the encoder an NV12 texture. It must not be written until its frame comes out.
// It runs on the stream's goroutine, the same one that calls close, and never after it: close ends the
// job channel, so an encode after close would panic.
func (e *nvEncoder) encode(tex unsafe.Pointer, pts time.Duration, keyframe bool) error {
	var bs unsafe.Pointer
	select {
	case bs = <-e.free:
	default:
		return errors.New("the encoder did not ask for a frame")
	}
	e.mu.Lock()
	reg, err := e.register(tex)
	if err != nil {
		e.mu.Unlock()
		e.free <- bs
		return err
	}
	mp := newNvBuf(size_NV_ENC_MAP_INPUT_RESOURCE, ver_MAP)
	mp.ptr(off_NV_ENC_MAP_INPUT_RESOURCE_registeredResource, reg)
	st := nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncMapInputResource), uintptr(e.enc), mp.addr())
	runtime.KeepAlive(mp)
	if st != 0 {
		e.mu.Unlock()
		e.free <- bs
		return e.nvErr("MapInputResource", st)
	}
	mapped := mp.getPtr(off_NV_ENC_MAP_INPUT_RESOURCE_mappedResource)
	pp := newNvBuf(size_NV_ENC_PIC_PARAMS, ver_PIC)
	pp.u32(off_NV_ENC_PIC_PARAMS_inputWidth, uint32(e.width))
	pp.u32(off_NV_ENC_PIC_PARAMS_inputHeight, uint32(e.height))
	pp.u32(off_NV_ENC_PIC_PARAMS_inputPitch, uint32(e.width))
	if keyframe {
		pp.u32(off_NV_ENC_PIC_PARAMS_encodePicFlags, picflag_FORCEIDR|picflag_OUTPUT_SPSPPS)
	}
	pp.u64(off_NV_ENC_PIC_PARAMS_inputTimeStamp, uint64(pts))
	pp.ptr(off_NV_ENC_PIC_PARAMS_inputBuffer, mapped)
	pp.ptr(off_NV_ENC_PIC_PARAMS_outputBitstream, bs)
	if ev, ok := e.events[bs]; ok && e.async {
		pp.u64(off_NV_ENC_PIC_PARAMS_completionEvent, uint64(ev))
	}
	pp.u32(off_NV_ENC_PIC_PARAMS_bufferFmt, nvBufferNV12)
	pp.u32(off_NV_ENC_PIC_PARAMS_pictureStruct, nvPicStructFrame)
	st = nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncEncodePicture), uintptr(e.enc), pp.addr())
	runtime.KeepAlive(pp)
	var rec recMark
	if st == 0 {
		rec = e.ref.given(pts, keyframe)
	}
	if st != 0 {
		nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncUnmapInputResource), uintptr(e.enc), uintptr(mapped))
		e.mu.Unlock()
		e.free <- bs
		return e.nvErr("EncodePicture", st)
	}
	e.mu.Unlock()
	e.jobs <- nvJob{bs: bs, mapped: mapped, pts: pts, at: time.Now(), depth: nvOutputBuffers - len(e.free), rec: rec}
	return nil
}

// outputLoop takes the finished frames out of the encoder in the order they went in.
func (e *nvEncoder) outputLoop() {
	defer close(e.done)
	undo, err := mtaThread()
	if err != nil {
		e.fail(err)
		return
	}
	defer undo()
	defer streamThread("Games")()
	for j := range e.jobs {
		if !e.awaitCompletion(j.bs) { // the bitstream is ready when its event is set; a stopping encoder gives up the frame
			e.fail(errors.New("encoder stopped before a frame was ready"))
			e.release(j)
			continue
		}
		var ready time.Duration
		if e.async {
			ready = time.Since(j.at)
		}
		lk := newNvBuf(size_NV_ENC_LOCK_BITSTREAM, ver_LOCK)
		lk.ptr(off_NV_ENC_LOCK_BITSTREAM_outputBitstream, j.bs)
		st := nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncLockBitstream), uintptr(e.enc), lk.addr())
		runtime.KeepAlive(lk)
		if st != 0 {
			e.fail(e.nvErr("LockBitstream", st))
			e.release(j)
			continue
		}
		n := lk.get32(off_NV_ENC_LOCK_BITSTREAM_bitstreamSizeInBytes)
		au := append([]byte(nil), unsafe.Slice((*byte)(lk.getPtr(off_NV_ENC_LOCK_BITSTREAM_bitstreamBufferPtr)), n)...)
		picType := lk.get32(off_NV_ENC_LOCK_BITSTREAM_pictureType)
		qp := lockFrameQP(lk)
		nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncUnlockBitstream), uintptr(e.enc), uintptr(j.bs))
		e.release(j)
		f := encodedFrame{data: au, keyframe: picType == nvPicTypeIDR, pts: j.pts, took: time.Since(j.at), ready: ready, qp: qp, depth: j.depth}
		f.keyframe = f.keyframe || hasIDR(f.data)
		if e.layers > 1 {
			f.layered = true
			f.data, f.layer = splitLayer(f.data)
		}
		e.mu.Lock()
		m := e.ref.came(f.pts, f.keyframe, f.layered, f.layer.tid, j.rec)
		e.mu.Unlock()
		f.recovery, f.base = m.set, m.base
		e.out(f)
	}
}

// release gives a finished frame's buffers back.
func (e *nvEncoder) release(j nvJob) {
	e.mu.Lock()
	nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncUnmapInputResource), uintptr(e.enc), uintptr(j.mapped))
	e.mu.Unlock()
	e.free <- j.bs
	select {
	case e.asked <- struct{}{}:
	default:
	}
}

// setBitrate changes the rate on the fly; changes under 3 % are not worth the encoder's time.
func (e *nvEncoder) setBitrate(bps uint32) {
	cur := e.bitrate.Load()
	if cur != 0 && uint64(bps) > cur*97/100 && uint64(bps) < cur*103/100 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.setRate(uint64(bps))
	rp := newNvBuf(size_NV_ENC_RECONFIGURE_PARAMS, ver_RECONF)
	copy(rp[off_NV_ENC_RECONFIGURE_PARAMS_reInitEncodeParams:], e.initP)
	st := nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncReconfigureEncoder), uintptr(e.enc), rp.addr())
	runtime.KeepAlive(rp)
	if st == 0 {
		e.bitrate.Store(uint64(bps))
	}
}

// drain lets out what the encoder holds, for at most timeout.
func (e *nvEncoder) drain(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for len(e.free) < nvOutputBuffers && time.Now().Before(deadline) && e.failed() == nil {
		time.Sleep(time.Millisecond)
	}
}

// close ends the session and releases everything.
func (e *nvEncoder) close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	e.stopping.Store(true)
	e.mu.Unlock()
	if e.enc != nil {
		eos := newNvBuf(size_NV_ENC_PIC_PARAMS, ver_PIC)
		eos.u32(off_NV_ENC_PIC_PARAMS_encodePicFlags, nvPicFlagEOS)
		// the end of stream carries a completion event too, in an asynchronous session (CAPTURE-FIX-3c item 2)
		if e.async && len(e.bufs) > 0 {
			if ev, ok := e.events[e.bufs[0]]; ok {
				eos.u64(off_NV_ENC_PIC_PARAMS_completionEvent, uint64(ev))
			}
		}
		nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncEncodePicture), uintptr(e.enc), eos.addr())
		runtime.KeepAlive(eos)
	}
	close(e.jobs)
	if !e.started {
		close(e.done)
	}
	select {
	case <-e.done:
		e.destroy()
	case <-time.After(2 * time.Second):
		// The output loop is stuck in the driver: the session is not destroyed under it, but it is once
		// the loop returns, so the slot (consumer cards allow a few sessions) is not lost for good.
		go func() { <-e.done; e.destroy() }()
	}
}

// destroy frees the session's resources; the output loop is over.
func (e *nvEncoder) destroy() {
	if e.enc != nil {
		e.unregisterCompletionEvents()
		for _, r := range e.regs {
			nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncUnregisterResource), uintptr(e.enc), uintptr(r))
		}
		for _, b := range e.bufs {
			nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncDestroyBitstreamBuffer), uintptr(e.enc), uintptr(b))
		}
		nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncDestroyEncoder), uintptr(e.enc))
		e.enc = nil
	}
}
