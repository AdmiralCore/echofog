//go:build windows

package nativecap

import (
	"encoding/binary"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

// TestNvencPresetDump prints how the presets differ for the low-latency tuning, the 32-bit words of NV_ENC_CONFIG
// of the driver's preset configuration (raw) and of the one the session is opened with (E30-NVHDR-1: P5 and P6 gave
// the same bytes). ECHOFOG_ENC_PRESET_DUMP=1 turns it on.
func TestNvencPresetDump(t *testing.T) {
	if os.Getenv("ECHOFOG_ENC_PRESET_DUMP") == "" {
		t.Skip("set ECHOFOG_ENC_PRESET_DUMP=1")
	}
	undo, err := mtaThread()
	if err != nil {
		t.Skip(err)
	}
	defer undo()
	d, err := newDevice()
	if err != nil {
		t.Skip(err)
	}
	defer d.close()
	guids := map[string][16]byte{"p1": nvGuidP1, "p2": nvGuidP2, "p3": nvGuidP3, "p4": nvGuidP4, "p5": nvGuidP5, "p6": nvGuidP6, "p7": nvGuidP7}
	raw, opened := map[string][]byte{}, map[string][]byte{}
	for _, p := range []string{"p1", "p2", "p3", "p4", "p5", "p6", "p7"} {
		t.Setenv("ECHOFOG_NV_PRESET", p)
		e, err := newNvEncoder(d, 1920, 1080, 60, 12000, 3, func(encodedFrame) {})
		if err != nil {
			t.Skipf("%s: %v", p, err)
		}
		opened[p] = append([]byte(nil), e.cfg...)
		for _, tuning := range []uint32{nvTuningLowLat, 1 /* high quality */} {
			pc := newNvBuf(size_NV_ENC_PRESET_CONFIG, ver_PRESET)
			pc.u32(off_NV_ENC_PRESET_CONFIG_presetCfg+off_NV_ENC_CONFIG_version, ver_CONFIG)
			codec, preset := nvGuidH264, guids[p]
			st := nvCall(e.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncGetEncodePresetConfigEx), uintptr(e.enc),
				uintptr(unsafe.Pointer(&codec)), uintptr(unsafe.Pointer(&preset)), uintptr(tuning), pc.addr())
			runtime.KeepAlive(pc)
			if st != 0 {
				t.Fatalf("%s tuning %d: status %d", p, tuning, st)
			}
			raw[fmt.Sprintf("%s/%d", p, tuning)] = append([]byte(nil), pc[off_NV_ENC_PRESET_CONFIG_presetCfg:off_NV_ENC_PRESET_CONFIG_presetCfg+size_NV_ENC_CONFIG]...)
		}
		e.close()
	}
	words := func(a, b []byte) string {
		var out []string
		for i := 0; i+4 <= len(a); i += 4 {
			x, y := binary.LittleEndian.Uint32(a[i:]), binary.LittleEndian.Uint32(b[i:])
			if x != y {
				out = append(out, fmt.Sprintf("+%d: %#x/%#x", i, x, y))
			}
		}
		if len(out) == 0 {
			return "the same"
		}
		return strings.Join(out, ", ")
	}
	rc := off_NV_ENC_CONFIG_rcParams
	for _, pair := range [][2]string{{"p1", "p4"}, {"p4", "p5"}, {"p5", "p6"}, {"p6", "p7"}} {
		t.Logf("PRESETDIFF %s/%s opened: %s", pair[0], pair[1], words(opened[pair[0]], opened[pair[1]]))
		for _, tuning := range []uint32{nvTuningLowLat, 1} {
			t.Logf("PRESETDIFF %s/%s raw tuning %d: %s", pair[0], pair[1], tuning,
				words(raw[fmt.Sprintf("%s/%d", pair[0], tuning)], raw[fmt.Sprintf("%s/%d", pair[1], tuning)]))
		}
	}
	for _, p := range []string{"p1", "p4", "p7"} {
		b := raw[fmt.Sprintf("%s/%d", p, nvTuningLowLat)]
		t.Logf("PRESETRAW %s low latency: gop %d rc flags %#x multiPass %d", p, binary.LittleEndian.Uint32(b[off_NV_ENC_CONFIG_gopLength:]),
			binary.LittleEndian.Uint32(b[rc+off_NV_ENC_RC_PARAMS_vbvInitialDelay+4:]), binary.LittleEndian.Uint32(b[rc+off_NV_ENC_RC_PARAMS_multiPass:]))
	}
}
