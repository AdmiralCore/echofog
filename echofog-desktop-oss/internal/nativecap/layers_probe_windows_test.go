//go:build windows

package nativecap

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"
)

// probeEncoder is the stream's encoder with a hook before every frame.
type probeEncoder struct {
	*nvEncoder
	n    int
	hook func(i int)
}

func (p *probeEncoder) encode(tex unsafe.Pointer, pts time.Duration, keyframe bool) error {
	p.hook(p.n)
	p.n++
	return p.nvEncoder.encode(tex, pts, keyframe)
}

// TestNvencLayerReconfigureProbe asks the encoder whether the count of temporal layers can change
// while it runs (E30-LAYERS-1V1-1): 3 layers, then 1 from frame 200, then 3 again from frame 400,
// without a reset and without asking for a keyframe. It reports what the driver says, whether a
// keyframe came, the frames per layer in each part, the size of the frames at the switches in
// periods of the pacer and whether ffmpeg decodes the whole stream.
//
//	ECHOFOG_LAYER_PROBE=clip.mkv go test -run LayerReconfigureProbe -v ./internal/nativecap/
func TestNvencLayerReconfigureProbe(t *testing.T) {
	src := os.Getenv("ECHOFOG_LAYER_PROBE")
	if src == "" {
		t.Skip("set ECHOFOG_LAYER_PROBE to a clip ffmpeg can read")
	}
	if err := Available(); err != nil {
		t.Skip(err)
	}
	const w, h, fps, kbps, first, second = 1920, 1080, 60, 8000, 200, 400
	for _, v := range []struct {
		name   string
		svcOff bool // the temporal SVC flag goes off with one layer, instead of only the count
	}{{"count only", false}, {"svc flag off", true}} {
		t.Run(v.name, func(t *testing.T) {
			var enc *nvEncoder
			set := func(layers int) uint32 {
				enc.mu.Lock()
				defer enc.mu.Unlock()
				hdr := off_NV_ENC_CONFIG_encodeCodecConfig
				flags := enc.cfg.get32(hdr)
				if v.svcOff && layers == 1 {
					flags &^= bits_H264_enableTemporalSVC
				} else {
					flags |= bits_H264_enableTemporalSVC
				}
				enc.cfg.u32(hdr, flags)
				enc.cfg.u32(hdr+off_NV_ENC_CONFIG_H264_numTemporalLayers, uint32(layers))
				rp := newNvBuf(size_NV_ENC_RECONFIGURE_PARAMS, ver_RECONF)
				copy(rp[off_NV_ENC_RECONFIGURE_PARAMS_reInitEncodeParams:], enc.initP)
				st := nvCall(enc.fn(off_NV_ENCODE_API_FUNCTION_LIST_nvEncReconfigureEncoder), uintptr(enc.enc), rp.addr())
				runtime.KeepAlive(rp)
				return st
			}
			var frames []encodedFrame
			var stream []byte
			mk := func(d *device, sink func(encodedFrame)) (frameEncoder, error) {
				e, err := newNvEncoderMode(d, w, h, fps, kbps, 3, sink, nvAsyncWanted())
				if err != nil {
					return nil, err
				}
				enc = e
				return &probeEncoder{nvEncoder: e, hook: func(i int) {
					switch i {
					case first:
						t.Logf("to 1 layer at frame %d: status %d", i, set(1))
					case second:
						t.Logf("to 3 layers at frame %d: status %d", i, set(3))
					}
				}}, nil
			}
			n, _, err := encodeClipWith(src, w, h, fps, 0, false, mk, func(f encodedFrame) {
				frames = append(frames, f)
				stream = append(stream, f.data...)
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(frames) != n || n <= second+60 {
				t.Fatalf("%d frames in, %d out", n, len(frames))
			}
			periods := func(b int) float64 { return float64(b) * 8 * fps / (2.5 * kbps * 1000) }
			for _, part := range [][2]int{{1, first}, {first, second}, {second, n}} {
				var perLayer [4]int
				var drop, keys, bytes, biggest int
				for _, f := range frames[part[0]:part[1]] {
					perLayer[f.layer.tid&3]++
					if f.layer.discardable {
						drop++
					}
					if f.keyframe {
						keys++
					}
					bytes += len(f.data)
					biggest = max(biggest, len(f.data))
				}
				count := part[1] - part[0]
				t.Logf("frames %d..%d: per layer %v, not referred to %d, keyframes %d, %.2f Mbit/s, biggest %.2f periods",
					part[0], part[1], perLayer, drop, keys, float64(bytes)*8*fps/float64(count)/1e6, periods(biggest))
			}
			for _, at := range []int{first, second} {
				var s []float64
				for _, f := range frames[at-3 : at+6] {
					s = append(s, float64(int(periods(len(f.data))*100))/100)
				}
				t.Logf("around frame %d, periods: %v", at, s)
			}
			path := filepath.Join(t.TempDir(), "probe.h264")
			if err := os.WriteFile(path, stream, 0o600); err != nil {
				t.Fatal(err)
			}
			if keep := os.Getenv("ECHOFOG_LAYER_PROBE_OUT"); keep != "" {
				_ = os.WriteFile(filepath.Join(keep, "probe-"+v.name+".h264"), stream, 0o600)
			}
			out, err := exec.Command("ffmpeg", "-v", "warning", "-i", path, "-f", "null", "-").CombinedOutput()
			t.Logf("ffmpeg decodes the stream: err %v, says %q", err, string(out))
		})
	}
}
