//go:build windows

package nativecap

import (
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
	TemporalAQ int
	BufferMs   int
	Layers     int
	IDR        string // "first", "10s", "2s"
}

func parseBenchConfig(get func(string) string) (benchConfig, error) { return benchConfig{}, nil }
func (c benchConfig) idrEvery(fps int) int                          { return -1 }

const frameCSVHeader = ""

func frameCSVRow(i int, f encodedFrame) string { return "" }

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
