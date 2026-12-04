//go:build windows

package nativecap

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLockFrameQP(t *testing.T) {
	lk := newNvBuf(size_NV_ENC_LOCK_BITSTREAM, ver_LOCK)
	lk.u32(off_NV_ENC_LOCK_BITSTREAM_pictureType, nvPicTypeIDR)
	lk.u32(68, 1)      // pictureStruct
	lk.u32(72, 31)     // frameAvgQP
	lk.u32(76, 123456) // frameSatd, the next field
	if got := lockFrameQP(lk); got != 31 {
		t.Fatalf("lockFrameQP = %d, want 31", got)
	}
}

func TestFrameAvgQPFollowsPictureStruct(t *testing.T) {
	if off_NV_ENC_LOCK_BITSTREAM_frameAvgQP != off_NV_ENC_LOCK_BITSTREAM_pictureType+8 {
		t.Fatalf("frameAvgQP at %d, pictureType at %d", off_NV_ENC_LOCK_BITSTREAM_frameAvgQP, off_NV_ENC_LOCK_BITSTREAM_pictureType)
	}
}

func rcBits(e *nvEncoder) uint32 {
	return e.cfg.get32(off_NV_ENC_CONFIG_rcParams + off_NV_ENC_RC_PARAMS_vbvInitialDelay + 4)
}

func newCfgOnly() *nvEncoder {
	return &nvEncoder{cfg: make(nvBuf, size_NV_ENC_CONFIG)}
}

func TestConfigureLeavesAQAloneByDefault(t *testing.T) {
	nvTune = nvTuning{}
	e := newCfgOnly()
	e.cfg.u32(off_NV_ENC_CONFIG_rcParams+off_NV_ENC_RC_PARAMS_vbvInitialDelay+4, bits_RC_enableAQ|0x8000) // the preset's own
	e.configure(1, 12000)
	if got := rcBits(e); got&bits_RC_enableAQ == 0 || got&0xf000 != 0x8000 {
		t.Fatalf("flag word %#x: the preset's AQ was touched without a switch", got)
	}
}

func TestConfigureAppliesAQ(t *testing.T) {
	defer func() { nvTune = nvTuning{} }()
	nvTune = nvTuning{aq: 2, aqStrength: 8, temporalAQ: 2}
	e := newCfgOnly()
	e.configure(1, 12000)
	got := rcBits(e)
	if got&bits_RC_enableAQ == 0 || (got>>12)&15 != 8 || got&256 == 0 {
		t.Fatalf("flag word %#x: want spatial AQ strength 8 and temporal AQ", got)
	}
	nvTune = nvTuning{aq: 1, temporalAQ: 1}
	e = newCfgOnly()
	e.cfg.u32(off_NV_ENC_CONFIG_rcParams+off_NV_ENC_RC_PARAMS_vbvInitialDelay+4, bits_RC_enableAQ|256|0x8000)
	e.configure(1, 12000)
	if got := rcBits(e); got&(bits_RC_enableAQ|256|0xf000) != 0 {
		t.Fatalf("flag word %#x: AQ off must clear the preset's AQ", got)
	}
}

func TestParseBenchConfig(t *testing.T) {
	env := map[string]string{"ECHOFOG_NV_PRESET": "p5", "ECHOFOG_ENC_BENCH_AQ": "12", "ECHOFOG_ENC_BENCH_TAQ": "1",
		"ECHOFOG_ENC_BENCH_BUFFER": "200", "ECHOFOG_ENC_BENCH_LAYERS": "3", "ECHOFOG_ENC_BENCH_IDR": "10s"}
	c, err := parseBenchConfig(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if c.AQ != 2 || c.AQStrength != 12 || c.TemporalAQ != 2 || c.BufferMs != 200 || c.Layers != 3 || c.IDR != "10s" || c.Preset != "p5" {
		t.Fatalf("config = %+v", c)
	}
	c, err = parseBenchConfig(func(string) string { return "" })
	if err != nil || c.AQ != 0 || c.TemporalAQ != 0 || c.Layers != 1 || c.IDR != "2s" || c.BufferMs != 100 {
		t.Fatalf("defaults = %+v %v", c, err)
	}
	env = map[string]string{"ECHOFOG_ENC_BENCH_AQ": "off"}
	if c, _ = parseBenchConfig(func(k string) string { return env[k] }); c.AQ != 1 {
		t.Fatalf("aq off = %+v", c)
	}
	env = map[string]string{"ECHOFOG_ENC_BENCH_AQ": "auto"}
	if c, _ = parseBenchConfig(func(k string) string { return env[k] }); c.AQ != 2 || c.AQStrength != 0 {
		t.Fatalf("aq auto = %+v", c)
	}
	env = map[string]string{"ECHOFOG_ENC_BENCH_IDR": "weekly"}
	if _, err = parseBenchConfig(func(k string) string { return env[k] }); err == nil {
		t.Fatal("an unknown IDR mode must be an error")
	}
}

func TestIDREvery(t *testing.T) {
	for _, c := range []struct {
		mode string
		fps  int
		want int
	}{{"first", 60, 0}, {"2s", 60, 120}, {"10s", 144, 1440}} {
		if got := (benchConfig{IDR: c.mode}).idrEvery(c.fps); got != c.want {
			t.Errorf("%s at %d fps: %d, want %d", c.mode, c.fps, got, c.want)
		}
	}
}

func TestFrameCSVRow(t *testing.T) {
	row := frameCSVRow(7, encodedFrame{data: make([]byte, 1234), keyframe: true, layered: true, layer: frameLayer{tid: 2}, qp: 33, took: 4500000})
	if row != "7,1234,I,2,33,4.50" {
		t.Fatalf("row = %q", row)
	}
	row = frameCSVRow(8, encodedFrame{data: make([]byte, 99), qp: 0})
	if !strings.HasPrefix(row, "8,99,P,0,0,") {
		t.Fatalf("row = %q", row)
	}
	if frameCSVHeader != "frame,bytes,type,layer,qp,took_ms" {
		t.Fatalf("header = %q", frameCSVHeader)
	}
}

// benchConfig is the matrix one bench run takes from the environment (PIC-M-1).
type benchConfig struct {
	Preset     string
	AQ         int // 0 the preset's own, 1 off, 2 on
	AQStrength int
	TemporalAQ int // 0 the preset's own, 1 off, 2 on
	MultiPass  int
	MinQP      int
	BufferMs   int
	BufferF    int // the rate buffer in frames, instead of BufferMs
	KeyScale   int // lowDelayKeyFrameScale, 0 the preset's own
	Layers     int
	IDR        string // "first", "10s", "2s"
}

// parseBenchConfig reads ECHOFOG_NV_PRESET (p1-p7, empty: the encoder's own P4) and ECHOFOG_ENC_BENCH_AQ (off, auto,
// 1-15), _TAQ (1 or 0), _BUFFER (ms of the bitrate, 100), _LAYERS (1 to 3), _IDR (first, 10s, 2s).
func parseBenchConfig(get func(string) string) (benchConfig, error) {
	c := benchConfig{Preset: get("ECHOFOG_NV_PRESET"), BufferMs: 100, Layers: 1, IDR: "2s"}
	switch a := get("ECHOFOG_ENC_BENCH_AQ"); a {
	case "":
	case "off":
		c.AQ = 1
	case "auto":
		c.AQ = 2
	default:
		n, err := strconv.Atoi(a)
		if err != nil || n < 1 || n > 15 {
			return c, fmt.Errorf("ECHOFOG_ENC_BENCH_AQ=%q: off, auto or 1-15", a)
		}
		c.AQ, c.AQStrength = 2, n
	}
	switch a := get("ECHOFOG_ENC_BENCH_TAQ"); a {
	case "":
	case "0":
		c.TemporalAQ = 1
	case "1":
		c.TemporalAQ = 2
	default:
		return c, fmt.Errorf("ECHOFOG_ENC_BENCH_TAQ=%q: 0 or 1", a)
	}
	if v := get("ECHOFOG_ENC_BENCH_MULTIPASS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 2 {
			return c, fmt.Errorf("ECHOFOG_ENC_BENCH_MULTIPASS=%q: 0 to 2", v)
		}
		c.MultiPass = n
	}
	if v := get("ECHOFOG_ENC_BENCH_MINQP"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 51 {
			return c, fmt.Errorf("ECHOFOG_ENC_BENCH_MINQP=%q: 1 to 51", v)
		}
		c.MinQP = n
	}
	if v := get("ECHOFOG_ENC_BENCH_BUFFER"); v != "" {
		num, frames := strings.CutSuffix(v, "f")
		n, err := strconv.Atoi(num)
		if err != nil || n <= 0 {
			return c, fmt.Errorf("ECHOFOG_ENC_BENCH_BUFFER=%q: milliseconds, or frames as 2f", v)
		}
		if frames {
			c.BufferF = n
		} else {
			c.BufferMs = n
		}
	}
	if v := get("ECHOFOG_ENC_BENCH_KEYSCALE"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 255 {
			return c, fmt.Errorf("ECHOFOG_ENC_BENCH_KEYSCALE=%q: 1 to 255", v)
		}
		c.KeyScale = n
	}
	if v := get("ECHOFOG_ENC_BENCH_LAYERS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 3 {
			return c, fmt.Errorf("ECHOFOG_ENC_BENCH_LAYERS=%q: 1 to 3", v)
		}
		c.Layers = n
	}
	if v := get("ECHOFOG_ENC_BENCH_IDR"); v != "" {
		if v != "first" && v != "10s" && v != "2s" {
			return c, fmt.Errorf("ECHOFOG_ENC_BENCH_IDR=%q: first, 10s or 2s", v)
		}
		c.IDR = v
	}
	return c, nil
}

// buffer is the rate buffer of a run at fps.
func (c benchConfig) buffer(fps int) time.Duration {
	if c.BufferF > 0 {
		return time.Duration(c.BufferF) * time.Second / time.Duration(fps)
	}
	return time.Duration(c.BufferMs) * time.Millisecond
}

// apply puts the run's choices into the encoder's switches, until the test ends.
func (c benchConfig) apply(t *testing.T, fps int) {
	b, tune := rateBuffer, nvTune
	t.Cleanup(func() { rateBuffer, nvTune = b, tune })
	rateBuffer = c.buffer(fps)
	nvTune = nvTuning{aq: c.AQ, aqStrength: c.AQStrength, temporalAQ: c.TemporalAQ, multiPass: c.MultiPass, minQP: c.MinQP, keyScale: c.KeyScale}
	t.Setenv("ECHOFOG_NV_PRESET", c.Preset)
}

// idrEvery is the keyframe distance in frames; 0: only the first frame is one.
func (c benchConfig) idrEvery(fps int) int {
	switch c.IDR {
	case "2s":
		return 2 * fps
	case "10s":
		return 10 * fps
	}
	return 0
}

const frameCSVHeader = "frame,bytes,type,layer,qp,took_ms"

// frameCSVRow is one frame of the bench's CSV: size, type, temporal layer, average QP, encode time.
func frameCSVRow(i int, f encodedFrame) string {
	typ := "P"
	if f.keyframe {
		typ = "I"
	}
	return fmt.Sprintf("%d,%d,%s,%d,%d,%.2f", i, len(f.data), typ, f.layer.tid, f.qp, float64(f.took)/1e6)
}

// TestNvencQualityBench is TestEncoderQualityBench for the encoder the stream really uses, NVENC called directly: the
// same clip, the matrix from the environment (see parseBenchConfig), a CSV a frame and the .h264 for ffmpeg
// (tools/vmaf-compare.mjs).
//
//	ECHOFOG_ENC_BENCH=clip.mkv ECHOFOG_ENC_BENCH_OUT=dir ECHOFOG_ENC_BENCH_NAME=run1 go test -run TestNvencQualityBench -v ./internal/nativecap/
//
// _SIZE (1920x1080), _FPS (60), _KBPS (12000) as in TestEncoderQualityBench; frames go in at the frame rate unless
// _PACE=0; the session is asynchronous as the stream's
// is unless ECHOFOG_NV_ASYNC=0.
func TestNvencQualityBench(t *testing.T) {
	src := os.Getenv("ECHOFOG_ENC_BENCH")
	if src == "" {
		t.Skip("set ECHOFOG_ENC_BENCH to a clip ffmpeg can read")
	}
	if err := Available(); err != nil {
		t.Skip(err)
	}
	cfg, err := parseBenchConfig(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	w, h := 1920, 1080
	if s := os.Getenv("ECHOFOG_ENC_BENCH_SIZE"); s != "" {
		_, _ = fmt.Sscanf(s, "%dx%d", &w, &h)
	}
	fps := envInt("ECHOFOG_ENC_BENCH_FPS", 60)
	kbps := envInt("ECHOFOG_ENC_BENCH_KBPS", 12000)
	name := os.Getenv("ECHOFOG_ENC_BENCH_NAME")
	if name == "" {
		name = "nvenc"
	}
	cfg.apply(t, fps)

	var out, csvw io.Writer = io.Discard, io.Discard
	if dir := os.Getenv("ECHOFOG_ENC_BENCH_OUT"); dir != "" {
		f, err := os.Create(filepath.Join(dir, name+".h264"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		c, err := os.Create(filepath.Join(dir, name+".csv"))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		out, csvw = f, c
	}
	fmt.Fprintln(csvw, frameCSVHeader)
	var frames []encodedFrame
	mk := func(d *device, sink func(encodedFrame)) (frameEncoder, error) {
		e, err := newNvEncoderMode(d, w, h, fps, kbps, cfg.Layers, sink, nvAsyncWanted())
		if err != nil {
			return nil, err
		}
		return withLayerSwitches(e)
	}
	n, wall, err := encodeClipWith(src, w, h, fps, cfg.idrEvery(fps), os.Getenv("ECHOFOG_ENC_BENCH_PACE") != "0", mk, func(f encodedFrame) {
		_, _ = out.Write(f.data)
		fmt.Fprintln(csvw, frameCSVRow(len(frames), f))
		frames = append(frames, f)
	})
	if err != nil {
		t.Fatal(err)
	}
	var qpSum, qpN, bytes, keys int
	var took []time.Duration
	for _, f := range frames {
		bytes += len(f.data)
		took = append(took, f.took)
		if f.keyframe {
			keys++
		}
		if f.qp > 0 {
			qpSum += f.qp
			qpN++
		}
	}
	slices.Sort(took)
	if len(frames) != n {
		t.Fatalf("%d frames in, %d out", n, len(frames))
	}
	if qpN == 0 {
		t.Fatal("the encoder reported no QP: frameAvgQP is not at the offset read")
	}
	t.Logf("%s: %d frames, %.2f Mbit/s, QP avg %.1f, keyframes %d, a frame takes p95 %.1f ms, %.0f frames/s in all",
		name, n, float64(bytes)*8/(float64(n)/float64(fps))/1e6, float64(qpSum)/float64(qpN), keys, ms(took[len(took)*95/100]), float64(n)/wall.Seconds())
}

func TestStreamAccountsQP(t *testing.T) {
	s := &Stream{}
	t0 := time.Unix(1000, 0)
	s.account(encodedFrame{data: []byte{1}, keyframe: true, qp: 30}, t0)
	s.account(encodedFrame{data: []byte{1}, qp: 40}, t0.Add(300*time.Millisecond))
	s.account(encodedFrame{data: []byte{1}, qp: 50}, t0.Add(600*time.Millisecond))
	s.account(encodedFrame{data: []byte{1}, qp: 20}, t0.Add(1100*time.Millisecond))
	st := s.Stats()
	if st.Encoded != 4 || st.Keyframes != 1 {
		t.Fatalf("encoded %d keyframes %d", st.Encoded, st.Keyframes)
	}
	if st.QPAvg != 40 || st.QPMax != 50 {
		t.Fatalf("QPAvg %v QPMax %v, want 40 and 50", st.QPAvg, st.QPMax)
	}
}

func TestConfigureMultiPassAndMinQP(t *testing.T) {
	defer func() { nvTune = nvTuning{} }()
	nvTune = nvTuning{}
	e := newCfgOnly()
	e.configure(1, 12000)
	rc := off_NV_ENC_CONFIG_rcParams
	if e.cfg.get32(rc+off_NV_ENC_RC_PARAMS_multiPass) != 0 || rcBits(e)&1 != 0 {
		t.Fatal("defaults must leave the second pass and the QP floor off")
	}
	nvTune = nvTuning{multiPass: 1, minQP: 18}
	e = newCfgOnly()
	e.configure(1, 12000)
	if e.cfg.get32(rc+off_NV_ENC_RC_PARAMS_multiPass) != 1 {
		t.Fatal("multiPass 1 not set")
	}
	if rcBits(e)&1 == 0 {
		t.Fatalf("enableMinQP not set: %#x", rcBits(e))
	}
	for i := 0; i < 3; i++ {
		if got := e.cfg.get32(rc + 40 + 4*i); got != 18 {
			t.Fatalf("minQP[%d] = %d, want 18", i, got)
		}
	}
}

func TestParseBenchConfigSecondPassAndFloor(t *testing.T) {
	env := map[string]string{"ECHOFOG_ENC_BENCH_MULTIPASS": "1", "ECHOFOG_ENC_BENCH_MINQP": "18"}
	c, err := parseBenchConfig(func(k string) string { return env[k] })
	if err != nil || c.MultiPass != 1 || c.MinQP != 18 {
		t.Fatalf("%+v %v", c, err)
	}
	env["ECHOFOG_ENC_BENCH_MULTIPASS"] = "5"
	if _, err = parseBenchConfig(func(k string) string { return env[k] }); err == nil {
		t.Fatal("multipass 5 must be an error")
	}
}

func TestParseBenchConfigBufferInFramesAndKeyScale(t *testing.T) {
	env := map[string]string{"ECHOFOG_ENC_BENCH_BUFFER": "2f", "ECHOFOG_ENC_BENCH_KEYSCALE": "3"}
	c, err := parseBenchConfig(func(k string) string { return env[k] })
	if err != nil || c.BufferF != 2 || c.KeyScale != 3 {
		t.Fatalf("%+v %v", c, err)
	}
	if got := c.buffer(60); got != time.Second/30 {
		t.Fatalf("two frames at 60 fps: %v", got)
	}
	env = map[string]string{"ECHOFOG_ENC_BENCH_BUFFER": "200"}
	if c, _ = parseBenchConfig(func(k string) string { return env[k] }); c.buffer(60) != 200*time.Millisecond {
		t.Fatalf("200 ms: %v", c.buffer(60))
	}
	for _, bad := range []map[string]string{{"ECHOFOG_ENC_BENCH_BUFFER": "0f"}, {"ECHOFOG_ENC_BENCH_KEYSCALE": "300"}} {
		if _, err = parseBenchConfig(func(k string) string { return bad[k] }); err == nil {
			t.Fatalf("%v must be an error", bad)
		}
	}
}

func TestBenchConfigApplies(t *testing.T) {
	defer func(b time.Duration, tune nvTuning) { rateBuffer, nvTune = b, tune }(rateBuffer, nvTune)
	c := benchConfig{Preset: "p3", MultiPass: 2, KeyScale: 4, BufferF: 1}
	c.apply(t, 60)
	if rateBuffer != time.Second/60 || nvTune.multiPass != 2 || nvTune.keyScale != 4 || os.Getenv("ECHOFOG_NV_PRESET") != "p3" {
		t.Fatalf("buffer %v tune %+v preset %q", rateBuffer, nvTune, os.Getenv("ECHOFOG_NV_PRESET"))
	}
}

func TestRateBufferOfOneFrameIsNotCutToWholeMilliseconds(t *testing.T) {
	defer func(b time.Duration) { rateBuffer = b }(rateBuffer)
	rateBuffer = time.Second / 60
	if got := bufferBits(12_000_000); got < 199_999 || got > 200_000 {
		t.Fatalf("one frame of 12 Mbit/s at 60 fps = %d bits, want 200000", got)
	}
}

func TestConfigureKeyFrameScale(t *testing.T) {
	defer func() { nvTune = nvTuning{} }()
	at := off_NV_ENC_CONFIG_rcParams + off_NV_ENC_RC_PARAMS_lowDelayKeyFrameScale
	nvTune = nvTuning{}
	e := newCfgOnly()
	e.cfg[at] = 1 // the preset's own
	e.configure(1, 12000)
	if e.cfg[at] != 1 {
		t.Fatalf("the preset's key frame scale was touched: %d", e.cfg[at])
	}
	nvTune = nvTuning{keyScale: 3}
	e = newCfgOnly()
	e.configure(1, 12000)
	if e.cfg[at] != 3 {
		t.Fatalf("key frame scale = %d, want 3", e.cfg[at])
	}
}
