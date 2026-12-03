//go:build windows

package nativecap

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"
)

const (
	devCreateQuery = 24
	ctxBegin       = 27
	ctxEnd         = 28
	ctxGetData     = 29

	queryTimestamp         = 2
	queryTimestampDisjoint = 3
)

// gpuTime is the GPU time in milliseconds of one call of work, averaged over n calls, by timestamp queries.
func gpuTime(t *testing.T, d *device, n int, work func()) float64 {
	query := func(kind uint32) unsafe.Pointer {
		desc := struct{ Query, Misc uint32 }{Query: kind}
		var q unsafe.Pointer
		if err := comCall(d.dev, devCreateQuery, uintptr(unsafe.Pointer(&desc)), uintptr(unsafe.Pointer(&q))).err("CreateQuery"); err != nil {
			t.Fatal(err)
		}
		return q
	}
	dis, from, to := query(queryTimestampDisjoint), query(queryTimestamp), query(queryTimestamp)
	defer release(dis)
	defer release(from)
	defer release(to)
	read := func(q unsafe.Pointer, p unsafe.Pointer, size uintptr) {
		for comCall(d.ctx, ctxGetData, uintptr(q), uintptr(p), size, 0) != sOK {
		}
	}
	comCall(d.ctx, ctxBegin, uintptr(dis))
	comCall(d.ctx, ctxEnd, uintptr(from))
	for range n {
		work()
	}
	comCall(d.ctx, ctxEnd, uintptr(to))
	comCall(d.ctx, ctxEnd, uintptr(dis))
	d.flush()
	var info struct {
		Frequency uint64
		Disjoint  int32
	}
	read(dis, unsafe.Pointer(&info), unsafe.Sizeof(info))
	var a, b uint64
	read(from, unsafe.Pointer(&a), 8)
	read(to, unsafe.Pointer(&b), 8)
	if info.Disjoint != 0 {
		t.Log("the GPU clock changed during the measurement")
	}
	return float64(b-a) / float64(info.Frequency) * 1000 / float64(n)
}

// readNV12 copies an NV12 texture to the CPU: h rows of luma, h/2 of interleaved chroma.
func readNV12(t *testing.T, d *device, staging, tex unsafe.Pointer, w, h int, out []byte) {
	d.copyResource(staging, tex)
	var mapped struct {
		Data       unsafe.Pointer
		RowPitch   uint32
		DepthPitch uint32
	}
	if err := comCall(d.ctx, ctxMap, uintptr(staging), 0, 1 /* D3D11_MAP_READ */, 0, uintptr(unsafe.Pointer(&mapped))).err("Map"); err != nil {
		t.Fatal(err)
	}
	for y := 0; y < h*3/2; y++ {
		copy(out[y*w:(y+1)*w], unsafe.Slice((*byte)(unsafe.Add(mapped.Data, uintptr(y)*uintptr(mapped.RowPitch))), w))
	}
	comCall(d.ctx, ctxUnmap, uintptr(staging), 0)
}

// TestScaleDump scales a clip's frames to NV12 the way the driver, our bicubic and our area filter do, and
// ffmpeg's bicubic as the reference, and writes each as raw NV12; it also times our passes on the GPU.
//
//	ECHOFOG_SCALE_DUMP=clip.mkv ECHOFOG_SCALE_SRC=2560x1440 ECHOFOG_SCALE_SIZE=1920x1080 ECHOFOG_SCALE_OUT=dir
//	go test -run TestScaleDump -v ./internal/nativecap/
func TestScaleDump(t *testing.T) {
	clip := os.Getenv("ECHOFOG_SCALE_DUMP")
	if clip == "" {
		t.Skip("set ECHOFOG_SCALE_DUMP to a clip ffmpeg can read")
	}
	var sw, sh, w, h int
	if _, err := fmt.Sscanf(os.Getenv("ECHOFOG_SCALE_SRC"), "%dx%d", &sw, &sh); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Sscanf(os.Getenv("ECHOFOG_SCALE_SIZE"), "%dx%d", &w, &h); err != nil {
		t.Fatal(err)
	}
	dir := os.Getenv("ECHOFOG_SCALE_OUT")
	frames := envInt("ECHOFOG_SCALE_FRAMES", 60)
	const toBGRA = "fps=6,scale=in_color_matrix=bt709:in_range=tv,format=bgra"
	ref := exec.Command("ffmpeg", "-v", "error", "-y", "-i", clip, "-vf",
		fmt.Sprintf("%s,scale=%d:%d:flags=bicubic+accurate_rnd+full_chroma_int:out_color_matrix=bt709:out_range=tv,format=nv12", toBGRA, w, h),
		"-frames:v", fmt.Sprint(frames), "-f", "rawvideo", filepath.Join(dir, "ref.nv12"))
	if msg, err := ref.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, msg)
	}
	d := testDevice(t)
	src := uploadBGRA(t, d, make([]byte, sw*sh*4), sw, sh)
	defer release(src)
	nv12, err := d.texture(texture2DDesc{Width: uint32(w), Height: uint32(h), Format: dxgiFormatNV12, BindFlags: d3d11BindRenderTarget})
	if err != nil {
		t.Fatal(err)
	}
	defer release(nv12)
	staging, err := d.texture(texture2DDesc{Width: uint32(w), Height: uint32(h), Format: dxgiFormatNV12, Usage: d3d11UsageStaging, CPUAccessFlags: d3d11CPUAccessRead})
	if err != nil {
		t.Fatal(err)
	}
	defer release(staging)
	for _, kind := range []string{"driver", "bicubic", "area"} {
		t.Setenv("ECHOFOG_SCALER", kind)
		conv, err := newConverter(d, uint32(sw), uint32(sh), uint32(w), uint32(h), false)
		if err != nil {
			t.Fatal(err)
		}
		if (conv.pre != nil) != (kind != "driver") {
			t.Fatalf("%s: scaler %v", kind, conv.pre)
		}
		view, err := conv.outputView(nv12)
		if err != nil {
			t.Fatal(err)
		}
		out, err := os.Create(filepath.Join(dir, kind+".nv12"))
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("ffmpeg", "-v", "error", "-i", clip, "-vf", toBGRA, "-frames:v", fmt.Sprint(frames), "-f", "rawvideo", "-")
		pipe, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		pix, yuv := make([]byte, sw*sh*4), make([]byte, w*h*3/2)
		n := 0
		for ; ; n++ {
			if _, err := io.ReadFull(pipe, pix); err != nil {
				break
			}
			comCall(d.ctx, ctxUpdateSubresource, uintptr(src), 0, 0, uintptr(unsafe.Pointer(&pix[0])), uintptr(sw*4), 0)
			if err := conv.convert(src, uint32(sw), uint32(sh), view); err != nil {
				t.Fatal(err)
			}
			readNV12(t, d, staging, nv12, w, h, yuv)
			if _, err := out.Write(yuv); err != nil {
				t.Fatal(err)
			}
		}
		_ = cmd.Wait()
		out.Close()
		if conv.pre != nil {
			gpuTime(t, d, 50, func() { _, _ = conv.pre.scale(src, uint32(sw), uint32(sh)) }) // warm the clocks up
			var runs []float64
			for range 7 {
				runs = append(runs, gpuTime(t, d, 300, func() {
					if _, err := conv.pre.scale(src, uint32(sw), uint32(sh)); err != nil {
						t.Fatal(err)
					}
				}))
			}
			slices.Sort(runs)
			clocks, _ := exec.Command("nvidia-smi", "--query-gpu=pstate,clocks.gr,clocks.mem,utilization.gpu", "--format=csv,noheader").Output()
			t.Logf("SCALE %s %dx%d to %dx%d: our passes %.3f ms of GPU a frame (median of 7 runs of 300, min %.3f, max %.3f; GPU %s)",
				kind, sw, sh, w, h, runs[3], runs[0], runs[6], strings.TrimSpace(string(clocks)))
		}
		all := gpuTime(t, d, 300, func() { _ = conv.convert(src, uint32(sw), uint32(sh), view) })
		t.Logf("SCALE %s %dx%d to %dx%d: %d frames, convert %.3f ms of GPU a frame (3D queue timestamps)", kind, sw, sh, w, h, n, all)
		release(view)
		conv.close()
	}
}

// TestScaleCost measures what our scaler adds to a frame, whole: the converter built (as on a change of size), the
// throughput and the latency to the mapped NV12 by the clock, and the whole convert on the 3D queue, against the
// driver's. ECHOFOG_SCALE_COST=1 turns it on.
func TestScaleCost(t *testing.T) {
	if os.Getenv("ECHOFOG_SCALE_COST") == "" {
		t.Skip("set ECHOFOG_SCALE_COST=1")
	}
	d := testDevice(t)
	for _, s := range [][4]int{{2560, 1440, 1920, 1080}, {3840, 2160, 1920, 1080}} {
		sw, sh, w, h := s[0], s[1], s[2], s[3]
		src := uploadBGRA(t, d, testPattern(sw, sh), sw, sh)
		nv12, err := d.texture(texture2DDesc{Width: uint32(w), Height: uint32(h), Format: dxgiFormatNV12, BindFlags: d3d11BindRenderTarget})
		if err != nil {
			t.Fatal(err)
		}
		staging, err := d.texture(texture2DDesc{Width: uint32(w), Height: uint32(h), Format: dxgiFormatNV12, Usage: d3d11UsageStaging, CPUAccessFlags: d3d11CPUAccessRead})
		if err != nil {
			t.Fatal(err)
		}
		out := make([]byte, w*h*3/2)
		for rep := range 3 {
			for _, kind := range []string{"driver", "bicubic"} {
				t.Setenv("ECHOFOG_SCALER", kind)
				var builds []float64
				var conv *converter
				for i := range 8 {
					at := time.Now()
					c, err := newConverter(d, uint32(sw), uint32(sh), uint32(w), uint32(h), false)
					if err != nil {
						t.Fatal(err)
					}
					builds = append(builds, float64(time.Since(at).Microseconds())/1000)
					if i == 7 {
						conv = c
					} else {
						c.close()
					}
				}
				view, err := conv.outputView(nv12)
				if err != nil {
					t.Fatal(err)
				}
				do := func() {
					if err := conv.convert(src, uint32(sw), uint32(sh), view); err != nil {
						t.Fatal(err)
					}
				}
				for range 300 {
					do()
				}
				readNV12(t, d, staging, nv12, w, h, out)
				const n = 1000
				at := time.Now()
				for range n {
					do()
				}
				readNV12(t, d, staging, nv12, w, h, out)
				through := float64(time.Since(at).Microseconds()) / 1000 / n
				var lat []float64
				for range 200 {
					at := time.Now()
					do()
					readNV12(t, d, staging, nv12, w, h, out)
					lat = append(lat, float64(time.Since(at).Microseconds())/1000)
				}
				slices.Sort(lat)
				queue := gpuTime(t, d, 300, do)
				slices.Sort(builds)
				clocks, _ := exec.Command("nvidia-smi", "--query-gpu=pstate,utilization.gpu", "--format=csv,noheader").Output()
				t.Logf("COST %dx%d->%dx%d %-7s rep%d: by the clock %.3f ms/frame, latency median %.3f p90 %.3f, 3D queue %.3f ms; building the converter median %.1f ms, max %.1f (GPU %s)",
					sw, sh, w, h, kind, rep, through, lat[100], lat[180], queue, builds[4], builds[7], strings.TrimSpace(string(clocks)))
				release(view)
				conv.close()
			}
		}
		release(staging)
		release(nv12)
		release(src)
	}
}
