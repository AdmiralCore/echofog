//go:build windows

package nativecap

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Media Foundation's hardware H.264 encoders (NVIDIA, AMD, Intel) are asynchronous MFTs: they say
// when they want a frame and when one is ready, through events. Frames go in as D3D11 textures
// of the shared device, so nothing is copied to the CPU before the bits come out.
var (
	iidIMFTransform           = guid("bf94c121-5b05-4e6f-8000-ba598961414d")
	iidIMFMediaEventGenerator = guid("2cd0bd52-bcd5-4b89-b62c-eadc0c031e7d")
	iidICodecAPI              = guid("901db4c7-31ce-41a2-85dc-8fa0bf41b8da")
	iidIMFShutdown            = guid("97ec2ea4-0e42-4937-97ac-9d6d328824e1")
	iidIMF2DBuffer            = guid("7dc9d5f9-9ed9-44ec-9bbf-0600bb589fbb")
	mftCategoryVideoEncoder   = guid("f79eac7d-e545-4387-bdee-d647d7bde42a")
	mfMediaTypeVideo          = guid("73646976-0000-0010-8000-00aa00389b71")
	mfVideoFormatNV12         = guid("3231564e-0000-0010-8000-00aa00389b71")
	mfVideoFormatH264         = guid("34363248-0000-0010-8000-00aa00389b71")
	mfMTMajorType             = guid("48eba18e-f8c9-4687-bf11-0a74c9f96a8f")
	mfMTSubtype               = guid("f7e34c9a-42e8-4714-b74b-cb29d72c35e5")
	mfMTFrameSize             = guid("1652c33d-d6b2-4012-b834-72030849a37d")
	mfMTFrameRate             = guid("c459a2e8-3d2c-4e44-b132-fee5156c7bb0")
	mfMTAvgBitrate            = guid("20332624-fb0d-4d9e-bd0d-cbf6786c102e")
	mfMTInterlaceMode         = guid("e2724bb8-e676-4806-b4b2-a8d6efb44ccd")
	mfMTPixelAspectRatio      = guid("c6376a1e-8d0a-4027-be45-6d9a0ad39bb6")
	mfMTMpeg2Profile          = guid("ad76a80b-2d5c-4e0b-b375-64e520137036")
	mfMTVideoNominalRange     = guid("c21b8ee5-b956-4071-8daf-325edf5cab11")
	mfMTYUVMatrix             = guid("3e23d450-2c75-4d25-a00e-b91670d12327")
	mfMTVideoPrimaries        = guid("dbfbe4d7-0740-4ee0-8192-850ab0e21935")
	mfMTTransferFunction      = guid("5fb0fce9-be5c-4935-a811-ec838f8eed93")
	mfTransformAsync          = guid("f81a699a-649a-497d-8c73-29f8fed6ad7a")
	mfTransformAsyncUnlock    = guid("e5666d6b-3422-4eb6-a421-da7db1f8e207")
	mftEnumAdapterLUID        = guid("1d39518c-e220-4da8-a07f-ba172552d6b1")
	mftFriendlyName           = guid("314ffbae-5b41-4c95-9c19-4e7d586face3")
	mfSampleCleanPoint        = guid("9cdf01d8-a0f0-43ba-b077-eaa06cbd728a")
	codecRateControlMode      = guid("1c0608e9-370c-4710-8a58-cb6181c42423")
	codecMeanBitRate          = guid("f7222374-2144-4815-b550-a37f8e12ee52")
	codecBufferSize           = guid("0db96574-b6a4-4c8b-8106-3773de0310cd")
	codecLowLatencyMode       = guid("9c27891a-ed7a-40e1-88e8-b22727a024ee")
	codecGOPSize              = guid("95f31b26-95a4-41aa-9303-246a7fc6eef1")
	codecForceKeyFrame        = guid("398c1b98-8353-475a-9ef2-8f265d260345")
	codecBPictureCount        = guid("8d390aac-dc5c-4200-b57f-814d04babab2")
	codecCABAC                = guid("ee6cad62-d305-4248-a50e-e1b255f7caf8")
	codecQualityVsSpeed       = guid("98332df8-03cd-476b-89fa-3f9e442dec9f")
	codecTemporalLayerCount   = guid("19caebff-b74d-4cfd-8c27-c2f9d97d5f52")
	codecMaxTemporalLayers    = guid("9c668cfe-08e1-424a-934e-b764b064802a")
)

// vtable slots
const (
	attrGetUINT32        = 7
	attrGetUINT64        = 8
	attrGetString        = 12
	attrGetStringLength  = 11
	attrSetUINT32        = 21
	attrSetUINT64        = 22
	attrSetGUID          = 24
	activateObject       = 33
	activateShutdown     = 34
	shutdownShutdown     = 3
	mediaTypeGetMajor    = 33
	eventGetType         = 33
	eventGetStatus       = 35
	sampleSetTime        = 36
	sampleGetTime        = 35
	sampleSetDuration    = 38
	sampleToContiguous   = 41
	sampleAddBuffer      = 42
	bufferLock           = 3
	bufferUnlock         = 4
	bufferSetLength      = 6
	buffer2DContigLength = 7
	dxgiManagerReset     = 7
	genGetEvent          = 3
	codecIsSupported     = 3
	codecGetValue        = 8
	codecSetValue        = 9

	mftGetOutputStreamInfo   = 7
	mftGetAttributes         = 8
	mftGetInputAvailableType = 13
	mftGetOutputAvailType    = 14
	mftSetInputType          = 15
	mftSetOutputType         = 16
	mftProcessMessage        = 23
	mftProcessInput          = 24
	mftProcessOutput         = 25

	mftMessageCommandFlush     = 0
	mftMessageCommandDrain     = 1
	mftMessageSetD3DManager    = 2
	mftMessageBeginStreaming   = 0x10000000
	mftMessageEndStreaming     = 0x10000001
	mftMessageEndOfStream      = 0x10000002
	mftMessageStartOfStream    = 0x10000003
	meTransformNeedInput       = 601
	meTransformHaveOutput      = 602
	meTransformDrainComplete   = 603
	mftOutputProvidesSamples   = 0x100
	mftOutputCanProvideSamples = 0x200
	mfETransformStreamChange   = hresult(-1072861855) // 0xC00D6D61
	mfETransformNeedMoreInput  = hresult(-1072861838) // 0xC00D6D72
	eAVEncH264VProfileHigh     = 100
	rateControlCBR             = 0
)

// variant is a VARIANT as ICodecAPI takes it.
type variant struct {
	vt  uint16
	_   [3]uint16
	val uint64
	_   uint64
}

const (
	vtUI4  = 19
	vtBool = 11
)

// mfStartup initializes Media Foundation for this process. It may be called any number of times:
// the platform counts the calls.
func mfStartup() error {
	return procCall(procMFStartup, 0x20070 /* MF_VERSION */, 0 /* MFSTARTUP_FULL */).err("MFStartup")
}

// setU32, setU64, setGUID, getU32, getU64 and getString read and write attributes of an IMFAttributes:
// a media type, a sample, or an encoder's activation object.
func setU32(attrs unsafe.Pointer, key *windows.GUID, v uint32) error {
	return comCall(attrs, attrSetUINT32, uintptr(unsafe.Pointer(key)), uintptr(v)).err("SetUINT32")
}

func setU64(attrs unsafe.Pointer, key *windows.GUID, v uint64) error {
	return comCall(attrs, attrSetUINT64, uintptr(unsafe.Pointer(key)), uintptr(v)).err("SetUINT64")
}

func setGUID(attrs unsafe.Pointer, key, v *windows.GUID) error {
	return comCall(attrs, attrSetGUID, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(v))).err("SetGUID")
}

func getU32(attrs unsafe.Pointer, key *windows.GUID) (uint32, bool) {
	var v uint32
	return v, comCall(attrs, attrGetUINT32, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&v))) >= 0
}

func getU64(attrs unsafe.Pointer, key *windows.GUID) (uint64, bool) {
	var v uint64
	return v, comCall(attrs, attrGetUINT64, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&v))) >= 0
}

func getString(attrs unsafe.Pointer, key *windows.GUID) string {
	var n uint32
	if comCall(attrs, attrGetStringLength, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&n))) < 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	if comCall(attrs, attrGetString, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&buf[0])), uintptr(n+1), 0) < 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}

// encodedFrame is one access unit out of the encoder, in Annex-B.
type encodedFrame struct {
	data     []byte
	keyframe bool
	pts      time.Duration // the time the frame went in with
	took     time.Duration // from going in to coming out
	ready    time.Duration // from going in to the encoder saying it is done; 0 when it does not say (synchronous)
	layered  bool          // the encoder makes temporal layers: layer says this frame's
	layer    frameLayer
	qp       int  // the frame's average quantiser, 0 when the encoder does not say
	depth    int  // frames inside the encoder right after this one went in, 0 when it does not say
	recovery bool // it refers to no picture newer than the one that went in at base
	base     time.Duration
}

// frameEncoder is what the stream needs of an encoder: Media Foundation's (mfEncoder) or the NVIDIA
// encoder called directly (nvEncoder).
type frameEncoder interface {
	ready() bool
	encode(tex unsafe.Pointer, pts time.Duration, keyframe bool) error
	setBitrate(bps uint32)
	drain(timeout time.Duration)
	close()
	failed() error
	askedChan() <-chan struct{} // wakes whoever waits for the encoder to want a frame
	rateBps() uint64
	label() string
	layerCount() int
}

func (e *mfEncoder) askedChan() <-chan struct{} { return e.asked }
func (e *mfEncoder) rateBps() uint64            { return uint64(e.bitrate.Load()) }
func (e *mfEncoder) label() string              { return e.name }
func (e *mfEncoder) layerCount() int            { return e.layers }

// mfEncoder is one hardware H.264 encoder running on the shared device.
type mfEncoder struct {
	name          string
	mft, codec    unsafe.Pointer // IMFTransform, ICodecAPI
	events        unsafe.Pointer // IMFMediaEventGenerator
	manager       unsafe.Pointer // IMFDXGIDeviceManager
	activate      unsafe.Pointer
	provides      bool   // the encoder makes its own output samples
	outSize       uint32 // otherwise, how large ours must be
	width, height int
	fps           int
	layers        int // temporal layers the encoder makes, 1: none (see enableTemporalLayers)

	credits  atomic.Int32  // inputs the encoder asked for and did not get yet
	asked    chan struct{} // wakes whoever waits for the encoder to want a frame
	bitrate  atomic.Uint32
	mu       sync.Mutex
	inFlight map[int64]time.Time // pts (100 ns) -> when it went in
	out      func(encodedFrame)
	done     chan struct{}
	looping  bool // the event loop runs; done closes when it ends
	err      atomic.Pointer[error]
	sps, pps []byte // the last parameter sets, put before an IDR that comes without them
}

// hardwareEncoders lists the hardware H.264 encoders that take NV12, best first; free releases
// the list.
func hardwareEncoders() ([]unsafe.Pointer, func(), error) {
	in := [2]windows.GUID{mfMediaTypeVideo, mfVideoFormatNV12}
	out := [2]windows.GUID{mfMediaTypeVideo, mfVideoFormatH264}
	var list unsafe.Pointer
	var count uint32
	const flags = 0x4 | 0x40 // MFT_ENUM_FLAG_HARDWARE | MFT_ENUM_FLAG_SORTANDFILTER
	if err := procCall(procMFTEnumEx, uintptr(unsafe.Pointer(&mftCategoryVideoEncoder)), flags,
		uintptr(unsafe.Pointer(&in)), uintptr(unsafe.Pointer(&out)), uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&count))).err("MFTEnumEx"); err != nil {
		return nil, nil, err
	}
	if count == 0 {
		procCoTaskMemFree.Call(uintptr(list))
		return nil, nil, errors.New("no hardware H.264 encoder")
	}
	acts := unsafe.Slice((*unsafe.Pointer)(list), count)
	return acts, func() {
		for _, a := range acts {
			release(a)
		}
		procCoTaskMemFree.Call(uintptr(list))
	}, nil
}

// encoderQuality leans to speed (CODECAPI_AVEncCommonQualityVsSpeed): on an RTX 3070, 66 and 100
// took 2 ms more a 1080p frame than 33 and scored the same VMAF, within 0.7, on game-like and
// screen clips (TestEncoderQualityBench), and at 144 fps a frame has 7 ms.
const encoderQuality = 33

// rateBuffer is how much of the bitrate the encoder's rate buffer holds, which bounds how large a
// frame after a scene change gets: the same time at any frame rate (held in frames, six, it was
// 200 ms at 30 fps and 42 ms at 144). The NVIDIA encoder's keyframes ignore it (TestEncoderQualityBench:
// 90-215 ms of the bitrate whatever it is); the pacer spreads those. A larger buffer bought at
// most 0.6 VMAF in the same measurement.
var rateBuffer = 100 * time.Millisecond

// bufferBits is the rate buffer, in bits, for a bitrate: rateBuffer of it.
func bufferBits(bps uint64) uint64 { return bps * uint64(rateBuffer) / uint64(time.Second) }

// newMFEncoder opens the first hardware H.264 encoder of the device's adapter that takes NV12
// textures at this size. quality trades speed for picture (CODECAPI_AVEncCommonQualityVsSpeed,
// 0-100). out receives every frame, on the encoder's event goroutine.
func newMFEncoder(d *device, width, height, fps, bitrateKbps, quality, layers int, out func(encodedFrame)) (*mfEncoder, error) {
	if err := mfStartup(); err != nil {
		return nil, err
	}
	acts, free, err := hardwareEncoders()
	if err != nil {
		return nil, err
	}
	defer free()
	var errs []error
	for _, a := range acts {
		name := getString(a, &mftFriendlyName)
		if luid, ok := getU64(a, &mftEnumAdapterLUID); ok && d.adapterLUID != 0 && luid != d.adapterLUID {
			continue // an encoder of another GPU (a laptop with two)
		}
		e, err := openMFEncoder(d, a, name, width, height, fps, bitrateKbps, quality, layers, out)
		if err == nil {
			return e, nil
		}
		errs = append(errs, fmt.Errorf("%s: %w", name, err))
	}
	if len(errs) == 0 {
		return nil, errors.New("no hardware H.264 encoder on " + d.adapterName)
	}
	return nil, errors.Join(errs...)
}

// openMFEncoder activates one candidate MFT and gets it ready: unlocks its asynchronous mode, hands it
// the device manager (so frames stay on the GPU), sets what the stream needs through ICodecAPI, sets the
// media types and starts its event loop. On any failure what it opened is released again and the next
// candidate is tried by newMFEncoder.
func openMFEncoder(d *device, act unsafe.Pointer, name string, width, height, fps, bitrateKbps, quality, layers int, out func(encodedFrame)) (*mfEncoder, error) {
	e := &mfEncoder{name: name, width: width, height: height, fps: fps, out: out, inFlight: make(map[int64]time.Time),
		asked: make(chan struct{}, 1), done: make(chan struct{})}
	if err := comCall(act, activateObject, uintptr(unsafe.Pointer(&iidIMFTransform)), uintptr(unsafe.Pointer(&e.mft))).err("ActivateObject"); err != nil {
		return nil, err
	}
	addRef(act)
	e.activate = act
	fail := func(err error) (*mfEncoder, error) { e.close(); return nil, err }

	var attrs unsafe.Pointer
	if err := comCall(e.mft, mftGetAttributes, uintptr(unsafe.Pointer(&attrs))).err("GetAttributes"); err != nil {
		return fail(err)
	}
	async, _ := getU32(attrs, &mfTransformAsync)
	if async != 0 {
		_ = setU32(attrs, &mfTransformAsyncUnlock, 1)
	}
	release(attrs)
	if async == 0 {
		return fail(errors.New("not an asynchronous encoder"))
	}
	var err error
	if e.events, err = queryInterface(e.mft, &iidIMFMediaEventGenerator, "IMFMediaEventGenerator"); err != nil {
		return fail(err)
	}
	var token uint32
	if err := procCall(procMFCreateDXGIDeviceManager, uintptr(unsafe.Pointer(&token)), uintptr(unsafe.Pointer(&e.manager))).err("MFCreateDXGIDeviceManager"); err != nil {
		return fail(err)
	}
	if err := comCall(e.manager, dxgiManagerReset, uintptr(d.dev), uintptr(token)).err("ResetDevice"); err != nil {
		return fail(err)
	}
	if err := comCall(e.mft, mftProcessMessage, mftMessageSetD3DManager, uintptr(e.manager)).err("SET_D3D_MANAGER"); err != nil {
		return fail(err)
	}

	if e.codec, err = queryInterface(e.mft, &iidICodecAPI, "ICodecAPI"); err != nil {
		return fail(err)
	}
	bps := uint32(bitrateKbps * 1000)
	e.bitrate.Store(bps)
	// What the stream needs: low delay, a steady rate the network can plan for, keyframes only when
	// asked (a viewer joins or lost something), no B-frames (WebRTC decoders do not reorder).
	// The buffer holds about six frames, so a keyframe is a few frames' worth of bits, not a second's.
	e.setCodec(&codecLowLatencyMode, vtBool, 0xFFFF)
	e.setCodec(&codecRateControlMode, vtUI4, rateControlCBR)
	e.setCodec(&codecMeanBitRate, vtUI4, uint64(bps))
	e.setCodec(&codecBufferSize, vtUI4, bufferBits(uint64(bps)))
	e.setCodec(&codecGOPSize, vtUI4, uint64(fps*600))
	e.setCodec(&codecBPictureCount, vtUI4, 0)
	e.setCodec(&codecCABAC, vtBool, 0xFFFF)
	e.setCodec(&codecQualityVsSpeed, vtUI4, uint64(quality))
	e.layers = e.enableTemporalLayers(layers)

	if err := e.setTypes(); err != nil {
		return fail(err)
	}
	if e.layers > 1 {
		// a static property: some encoders take it before the types and forget it after
		if n, ok := e.getCodec(&codecTemporalLayerCount); ok && int(n) != e.layers {
			e.layers = max(int(n), 1)
		}
	}
	var info struct{ Flags, Size, Alignment uint32 }
	if err := comCall(e.mft, mftGetOutputStreamInfo, 0, uintptr(unsafe.Pointer(&info))).err("GetOutputStreamInfo"); err != nil {
		return fail(err)
	}
	e.provides = info.Flags&(mftOutputProvidesSamples|mftOutputCanProvideSamples) != 0
	e.outSize = max(info.Size, uint32(width*height*3/2))
	if err := comCall(e.mft, mftProcessMessage, mftMessageBeginStreaming, 0).err("BEGIN_STREAMING"); err != nil {
		return fail(err)
	}
	if err := comCall(e.mft, mftProcessMessage, mftMessageStartOfStream, 0).err("START_OF_STREAM"); err != nil {
		return fail(err)
	}
	e.looping = true
	go e.eventLoop()
	return e, nil
}

// getCodec reads a ULONG property of the encoder; ok is false where it has none.
func (e *mfEncoder) getCodec(key *windows.GUID) (uint64, bool) {
	if e.codec == nil {
		return 0, false
	}
	var v variant
	if comCall(e.codec, codecGetValue, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&v))) < 0 {
		return 0, false
	}
	return v.val & 0xffffffff, true
}

// enableTemporalLayers asks the encoder for want temporal layers (CODECAPI_AVEncVideoTemporalLayerCount)
// and returns how many it took: 1 where it has no such property, refuses the count or offers fewer.
// Hardware encoders may leave the property out; the stream then goes out as one layer.
func (e *mfEncoder) enableTemporalLayers(want int) int {
	if want <= 1 || e.codec == nil {
		return 1
	}
	if comCall(e.codec, codecIsSupported, uintptr(unsafe.Pointer(&codecTemporalLayerCount))) != 0 {
		return 1
	}
	if most, ok := e.getCodec(&codecMaxTemporalLayers); ok && most >= 1 {
		want = min(want, int(most))
	}
	if want <= 1 || !e.setCodec(&codecTemporalLayerCount, vtUI4, uint64(want)) {
		return 1
	}
	return want
}

// setCodec sets one ICodecAPI property. It reports false when the encoder does not take it (they
// silently differ in what they support, so a refusal is not an error) or when it is already closed.
func (e *mfEncoder) setCodec(key *windows.GUID, vt uint16, val uint64) bool {
	if e.codec == nil {
		return false // closed
	}
	v := variant{vt: vt, val: val}
	return comCall(e.codec, codecSetValue, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&v))) >= 0
}

// videoType makes a video media type of a subtype with the stream's size, rate and color.
func (e *mfEncoder) videoType(subtype *windows.GUID) (unsafe.Pointer, error) {
	var t unsafe.Pointer
	if err := procCall(procMFCreateMediaType, uintptr(unsafe.Pointer(&t))).err("MFCreateMediaType"); err != nil {
		return nil, err
	}
	_ = setGUID(t, &mfMTMajorType, &mfMediaTypeVideo)
	_ = setGUID(t, &mfMTSubtype, subtype)
	e.describe(t)
	return t, nil
}

// describe puts size, rate and color on a media type: BT.709, limited range, as the converter
// makes it, so the encoder can say so in the stream.
func (e *mfEncoder) describe(t unsafe.Pointer) {
	_ = setU64(t, &mfMTFrameSize, uint64(e.width)<<32|uint64(e.height))
	_ = setU64(t, &mfMTFrameRate, uint64(e.fps)<<32|1)
	_ = setU64(t, &mfMTPixelAspectRatio, 1<<32|1)
	_ = setU32(t, &mfMTInterlaceMode, 2) // progressive
	_ = setU32(t, &mfMTVideoNominalRange, 2)
	_ = setU32(t, &mfMTYUVMatrix, 1)
	_ = setU32(t, &mfMTVideoPrimaries, 2)
	_ = setU32(t, &mfMTTransferFunction, 5)
}

// setTypes sets the encoder's output type (H.264, High profile, the bitrate) and then its input
// type, which must be one it offers for NV12 with our size and color on it; the order is the one the
// asynchronous H.264 encoders accept.
func (e *mfEncoder) setTypes() error {
	ot, err := e.videoType(&mfVideoFormatH264)
	if err != nil {
		return err
	}
	_ = setU32(ot, &mfMTAvgBitrate, e.bitrate.Load())
	_ = setU32(ot, &mfMTMpeg2Profile, eAVEncH264VProfileHigh)
	err = comCall(e.mft, mftSetOutputType, 0, uintptr(ot), 0).err("SetOutputType")
	release(ot)
	if err != nil {
		return err
	}
	// the input type the encoder offers for NV12, with our size on it
	for i := 0; ; i++ {
		var it unsafe.Pointer
		if err := comCall(e.mft, mftGetInputAvailableType, 0, uintptr(i), uintptr(unsafe.Pointer(&it))).err("GetInputAvailableType"); err != nil {
			return fmt.Errorf("no NV12 input: %w", err)
		}
		var sub windows.GUID
		comCall(it, 10 /* GetGUID */, uintptr(unsafe.Pointer(&mfMTSubtype)), uintptr(unsafe.Pointer(&sub)))
		if sub != mfVideoFormatNV12 {
			release(it)
			continue
		}
		e.describe(it)
		err := comCall(e.mft, mftSetInputType, 0, uintptr(it), 0).err("SetInputType")
		release(it)
		return err
	}
}

// ready reports whether the encoder asked for a frame it did not get yet.
func (e *mfEncoder) ready() bool { return e.credits.Load() > 0 }

// encode hands the encoder an NV12 texture. It must not be written until its frame comes out.
func (e *mfEncoder) encode(tex unsafe.Pointer, pts time.Duration, keyframe bool) error {
	if e.credits.Add(-1) < 0 {
		e.credits.Add(1)
		return errors.New("the encoder did not ask for a frame")
	}
	var buf unsafe.Pointer
	if err := procCall(procMFCreateDXGISurfaceBuffer, uintptr(unsafe.Pointer(&iidID3D11Texture2D)), uintptr(tex), 0, 0, uintptr(unsafe.Pointer(&buf))).err("MFCreateDXGISurfaceBuffer"); err != nil {
		return err
	}
	defer release(buf)
	if b2, err := queryInterface(buf, &iidIMF2DBuffer, "IMF2DBuffer"); err == nil {
		var n uint32
		if comCall(b2, buffer2DContigLength, uintptr(unsafe.Pointer(&n))) >= 0 {
			comCall(buf, bufferSetLength, uintptr(n))
		}
		release(b2)
	}
	var sample unsafe.Pointer
	if err := procCall(procMFCreateSample, uintptr(unsafe.Pointer(&sample))).err("MFCreateSample"); err != nil {
		return err
	}
	defer release(sample)
	if err := comCall(sample, sampleAddBuffer, uintptr(buf)).err("AddBuffer"); err != nil {
		return err
	}
	t100 := int64(pts / 100)
	comCall(sample, sampleSetTime, uintptr(t100))
	comCall(sample, sampleSetDuration, uintptr(int64(time.Second/100)/int64(max(e.fps, 1))))
	if keyframe {
		e.setCodec(&codecForceKeyFrame, vtUI4, 1)
	}
	e.mu.Lock()
	e.inFlight[t100] = time.Now()
	e.mu.Unlock()
	if err := comCall(e.mft, mftProcessInput, 0, uintptr(sample), 0).err("ProcessInput"); err != nil {
		e.mu.Lock()
		delete(e.inFlight, t100)
		e.mu.Unlock()
		return err
	}
	return nil
}

// setBitrate changes the rate on the fly; small changes are not worth the encoder's time.
func (e *mfEncoder) setBitrate(bps uint32) {
	cur := e.bitrate.Load()
	if cur != 0 && bps > cur*97/100 && bps < cur*103/100 {
		return
	}
	if e.setCodec(&codecMeanBitRate, vtUI4, uint64(bps)) {
		e.bitrate.Store(bps)
		e.setCodec(&codecBufferSize, vtUI4, bufferBits(uint64(bps))) // the bound follows the rate
	}
}

// eventLoop runs on a goroutine of its own and is the only place that talks to the encoder's event
// queue. METransformNeedInput adds a credit (the encoder wants a frame; a waiting send is woken
// through asked), METransformHaveOutput collects the compressed frame (output). It ends when the
// queue ends (shutdown) or fails, and closes done.
func (e *mfEncoder) eventLoop() {
	defer close(e.done)
	undo, err := mtaThread()
	if err != nil {
		e.fail(err)
		return
	}
	defer undo()
	defer streamThread("Games")()
	for {
		var ev unsafe.Pointer
		if err := comCall(e.events, genGetEvent, 0, uintptr(unsafe.Pointer(&ev))).err("GetEvent"); err != nil {
			e.fail(err)
			return
		}
		var typ uint32
		var status hresult
		comCall(ev, eventGetType, uintptr(unsafe.Pointer(&typ)))
		comCall(ev, eventGetStatus, uintptr(unsafe.Pointer(&status)))
		release(ev)
		if err := status.err("encoder event"); err != nil {
			e.fail(err)
			return
		}
		switch typ {
		case meTransformNeedInput:
			e.credits.Add(1)
			select {
			case e.asked <- struct{}{}:
			default:
			}
		case meTransformHaveOutput:
			if err := e.output(); err != nil {
				e.fail(err)
				return
			}
		case meTransformDrainComplete:
			return
		}
	}
}

// fail records the first error that stopped the encoder; the stream's once-a-second check reads it.
func (e *mfEncoder) fail(err error) { e.err.CompareAndSwap(nil, &err) }

// failed returns the error that stopped the encoder, if any.
func (e *mfEncoder) failed() error {
	if p := e.err.Load(); p != nil {
		return *p
	}
	return nil
}

// output collects one compressed frame from the encoder (it provides the sample, or we hand it a
// buffer, as it says), turns it into Annex-B with parameter sets before every IDR, finds out whether it
// is a keyframe and which temporal layer it is, and passes it to the stream's callback. The encoder's
// new-output-type request (some do that once, before the first frame) is answered here.
func (e *mfEncoder) output() error {
	var buf struct {
		StreamID uint32
		Sample   unsafe.Pointer
		Status   uint32
		Events   unsafe.Pointer
	}
	if !e.provides {
		var mb unsafe.Pointer
		if err := procCall(procMFCreateMemoryBuffer, uintptr(e.outSize), uintptr(unsafe.Pointer(&mb))).err("MFCreateMemoryBuffer"); err != nil {
			return err
		}
		if err := procCall(procMFCreateSample, uintptr(unsafe.Pointer(&buf.Sample))).err("MFCreateSample"); err != nil {
			release(mb)
			return err
		}
		comCall(buf.Sample, sampleAddBuffer, uintptr(mb))
		release(mb)
	}
	var status uint32
	hr := comCall(e.mft, mftProcessOutput, 0, 1, uintptr(unsafe.Pointer(&buf)), uintptr(unsafe.Pointer(&status)))
	release(buf.Events)
	defer release(buf.Sample)
	switch {
	case hr == mfETransformStreamChange:
		// the encoder wants its output type again (some do this once, before the first frame)
		var t unsafe.Pointer
		if err := comCall(e.mft, mftGetOutputAvailType, 0, 0, uintptr(unsafe.Pointer(&t))).err("GetOutputAvailableType"); err != nil {
			return err
		}
		defer release(t)
		return comCall(e.mft, mftSetOutputType, 0, uintptr(t), 0).err("SetOutputType after a stream change")
	case hr == mfETransformNeedMoreInput:
		return nil
	case hr < 0:
		return hr.err("ProcessOutput")
	}
	if buf.Sample == nil {
		return nil
	}
	var t100 int64
	comCall(buf.Sample, sampleGetTime, uintptr(unsafe.Pointer(&t100)))
	clean, _ := getU32(buf.Sample, &mfSampleCleanPoint)
	var mb unsafe.Pointer
	if err := comCall(buf.Sample, sampleToContiguous, uintptr(unsafe.Pointer(&mb))).err("ConvertToContiguousBuffer"); err != nil {
		return err
	}
	defer release(mb)
	var data unsafe.Pointer
	var maxLen, curLen uint32
	if err := comCall(mb, bufferLock, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&maxLen)), uintptr(unsafe.Pointer(&curLen))).err("Lock"); err != nil {
		return err
	}
	au := append([]byte(nil), unsafe.Slice((*byte)(data), curLen)...)
	comCall(mb, bufferUnlock)

	e.mu.Lock()
	in, ok := e.inFlight[t100]
	for k := range e.inFlight {
		if k <= t100 {
			delete(e.inFlight, k)
		}
	}
	e.mu.Unlock()
	f := encodedFrame{data: e.withParameterSets(au), keyframe: clean != 0, pts: time.Duration(t100) * 100}
	if ok {
		f.took = time.Since(in)
	}
	f.keyframe = f.keyframe || hasIDR(f.data)
	if e.layers > 1 {
		f.layered = true
		f.data, f.layer = splitLayer(f.data)
	}
	e.out(f)
	return nil
}

// withParameterSets remembers SPS and PPS and puts them before an IDR that comes without them, so
// a viewer that joins on any keyframe can decode it.
func (e *mfEncoder) withParameterSets(au []byte) []byte {
	var sps, pps, idr bool
	for _, n := range annexBNALs(au) {
		switch n[0] & 0x1f {
		case 7:
			e.sps, sps = append(e.sps[:0], n...), true
		case 8:
			e.pps, pps = append(e.pps[:0], n...), true
		case 5:
			idr = true
		}
	}
	if !idr || (sps && pps) || e.sps == nil || e.pps == nil {
		return au
	}
	out := make([]byte, 0, len(au)+len(e.sps)+len(e.pps)+8)
	out = append(out, 0, 0, 0, 1)
	out = append(out, e.sps...)
	out = append(out, 0, 0, 0, 1)
	out = append(out, e.pps...)
	return append(out, au...)
}

// drain stops the encoder: what it holds comes out, then its event loop ends.
func (e *mfEncoder) drain(timeout time.Duration) {
	if e.mft == nil {
		return // closed
	}
	comCall(e.mft, mftProcessMessage, mftMessageEndOfStream, 0)
	if comCall(e.mft, mftProcessMessage, mftMessageCommandDrain, 0) < 0 {
		return
	}
	select {
	case <-e.done:
	case <-time.After(timeout):
	}
}

// close stops the encoder and releases it. Order matters: flush, stop streaming, drop the device
// manager, shut the MFT down (which ends the event queue and so the event loop), wait for the loop, and
// only then release. An asynchronous encoder works on threads of its own: releasing one a thread is
// still using took the process down.
func (e *mfEncoder) close() {
	if e.mft != nil {
		comCall(e.mft, mftProcessMessage, mftMessageCommandFlush, 0)
		comCall(e.mft, mftProcessMessage, mftMessageEndStreaming, 0)
		comCall(e.mft, mftProcessMessage, mftMessageSetD3DManager, 0)
		// An async encoder works on threads of its own. Shut down, its event queue ends our event
		// loop; only then may it be let go, or one of its threads still busy with a frame finds it
		// freed and takes the process down without a word (seen once, a level change on a loaded
		// computer, with a drain that did not finish).
		if sd, err := queryInterface(e.mft, &iidIMFShutdown, "IMFShutdown"); err == nil {
			comCall(sd, shutdownShutdown)
			release(sd)
		}
		if e.looping {
			select {
			case <-e.done:
			case <-time.After(2 * time.Second):
				// Leaked, not freed under the loop. The fields stay as they are: the loop reads
				// e.events and e.mft on every turn, and a nil there is a crash.
				return
			}
		}
	}
	release(e.codec)
	release(e.events)
	release(e.mft)
	if e.activate != nil {
		comCall(e.activate, activateShutdown)
		release(e.activate)
	}
	release(e.manager)
	e.codec, e.events, e.mft, e.activate, e.manager = nil, nil, nil, nil, nil
}
