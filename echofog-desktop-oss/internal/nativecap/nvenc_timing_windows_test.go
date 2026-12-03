//go:build windows

package nativecap

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"sync"
	"testing"
	"time"
	"unsafe"
)

// frameTiming is one frame of a timing run, times counted from the start of the run (PIC-M-2).
type frameTiming struct {
	due      time.Duration // when a capture at the asked rate would have it
	source   time.Duration // how long getting the frame into a texture took
	submit   time.Duration // when the encoder took it
	ready    time.Duration // when the driver said it was done (its completion event)
	out      time.Duration // when it came out: locked and copied
	blocked  bool          // the encoder had no free buffer when the frame was handed over: a live stream skips it
	inFlight int           // frames inside the encoder right after this one went in
}

// timingSum separates the two things "a frame takes 40 ms" can mean: a queue inside the pipeline (latency) and an
// encoder slower than the capture (throughput, frames a live stream would lose).
type timingSum struct {
	Frames      int
	OutFPS      float64 // frames coming out a second, first to last
	LatP50      float64 // ms, submitted to out
	LatP95      float64
	LatMax      float64
	LatP99      float64
	ReadyP50    float64 // ms, submitted to the completion event
	ReadyP95    float64
	ReadyP99    float64
	SourceP95   float64 // ms to get a frame into a texture: if over a frame period, the source is slow, not the encoder
	LateP95     float64 // ms, submitted after due
	Blocked     int     // frames that found the encoder full
	InFlightMax int
}

func summarizeTiming(t []frameTiming) timingSum {
	s := timingSum{Frames: len(t)}
	if len(t) == 0 {
		return s
	}
	var lat, src, late []time.Duration
	for _, r := range t {
		lat = append(lat, r.out-r.submit)
		src = append(src, r.source)
		late = append(late, r.submit-r.due)
		if r.blocked {
			s.Blocked++
		}
		s.InFlightMax = max(s.InFlightMax, r.inFlight)
	}
	pct := func(d []time.Duration, p int) float64 {
		slices.Sort(d)
		return ms(d[min(len(d)*p/100, len(d)-1)])
	}
	if span := t[len(t)-1].out - t[0].out; span > 0 {
		s.OutFPS = float64(len(t)-1) / span.Seconds()
	}
	s.LatP50, s.LatP95, s.LatMax = pct(lat, 50), pct(lat, 95), pct(lat, 100)
	s.SourceP95, s.LateP95 = pct(src, 95), pct(late, 95)
	return s
}

// TestNvencTiming times the stream's NVENC session frame by frame (PIC-M-2): when a frame was due, how long its source
// took, whether the encoder was full when it came, when it went in and came out.
//
//	ECHOFOG_ENC_TIMING=clip.mkv go test -run TestNvencTiming -v ./internal/nativecap/
//
// _SIZE, _FPS, _KBPS, _LAYERS and _IDR as for TestNvencQualityBench (ECHOFOG_ENC_BENCH_...). ECHOFOG_ENC_TIMING_LOAD=N
// loads the first N frames into textures beforehand and goes round them, so that ffmpeg and the upload are out of the
// loop (0, the default: every frame comes from ffmpeg as in the quality bench). _PACE=0 feeds as fast as the encoder
// takes frames: that is its throughput.
func TestNvencTiming(t *testing.T) {
	src := os.Getenv("ECHOFOG_ENC_TIMING")
	if src == "" {
		t.Skip("set ECHOFOG_ENC_TIMING to a clip ffmpeg can read")
	}
	if err := Available(); err != nil {
		t.Skip(err)
	}
	cfg, err := parseBenchConfig(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	w, h := 1920, 1080
	if v := os.Getenv("ECHOFOG_ENC_BENCH_SIZE"); v != "" {
		_, _ = fmt.Sscanf(v, "%dx%d", &w, &h)
	}
	fps := envInt("ECHOFOG_ENC_BENCH_FPS", 60)
	kbps := envInt("ECHOFOG_ENC_BENCH_KBPS", 12000)
	load := envInt("ECHOFOG_ENC_TIMING_LOAD", 0)
	pace := os.Getenv("ECHOFOG_ENC_TIMING_PACE") != "0"
	total := envInt("ECHOFOG_ENC_TIMING_FRAMES", 10*fps)

	undo, err := mtaThread()
	if err != nil {
		t.Fatal(err)
	}
	defer undo()
	d, err := newDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	staging, err := d.texture(texture2DDesc{Width: uint32(w), Height: uint32(h), Format: dxgiFormatNV12, Usage: d3d11UsageStaging, CPUAccessFlags: d3d11CPUAccessWrite})
	if err != nil {
		t.Fatal(err)
	}
	defer release(staging)
	textures := make([]unsafe.Pointer, 8) // a ring larger than the encoder ever holds
	if load > 0 {
		textures = make([]unsafe.Pointer, max(load, 8))
	}
	for i := range textures {
		if textures[i], err = d.texture(texture2DDesc{Width: uint32(w), Height: uint32(h), Format: dxgiFormatNV12, BindFlags: d3d11BindRenderTarget | d3d11BindVideoEncoder}); err != nil {
			t.Fatal(err)
		}
		defer release(textures[i])
	}
	cmd := exec.Command("ffmpeg", "-v", "error", "-stream_loop", "-1", "-i", src, "-vf", fmt.Sprintf("scale=%d:%d:flags=bicubic", w, h), "-pix_fmt", "nv12", "-f", "rawvideo", "-")
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop := func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }
	frame := make([]byte, w*h*3/2)
	upload := func(tex unsafe.Pointer) error {
		if _, err := io.ReadFull(pipe, frame); err != nil {
			return err
		}
		var mapped struct {
			Data       unsafe.Pointer
			RowPitch   uint32
			DepthPitch uint32
		}
		if err := comCall(d.ctx, ctxMap, uintptr(staging), 0, 2 /* D3D11_MAP_WRITE */, 0, uintptr(unsafe.Pointer(&mapped))).err("Map"); err != nil {
			return err
		}
		for y := 0; y < h*3/2; y++ {
			copy(unsafe.Slice((*byte)(unsafe.Add(mapped.Data, uintptr(y)*uintptr(mapped.RowPitch))), w), frame[y*w:(y+1)*w])
		}
		comCall(d.ctx, ctxUnmap, uintptr(staging), 0)
		d.copyResource(tex, staging)
		d.flush()
		return nil
	}
	if load > 0 {
		for _, tex := range textures {
			if err := upload(tex); err != nil {
				t.Fatal(err)
			}
		}
		stop()
	} else {
		defer stop()
	}

	rows := make([]frameTiming, total)
	var mu sync.Mutex
	var start time.Time
	n := 0
	enc, err := newNvEncoderMode(d, w, h, fps, kbps, cfg.Layers, func(encodedFrame) {
		mu.Lock()
		if n < total {
			rows[n].out = time.Since(start)
		}
		n++
		mu.Unlock()
	}, nvAsyncWanted())
	if err != nil {
		t.Fatal(err)
	}
	defer enc.close()
	every := cfg.idrEvery(fps)
	start = time.Now()
	for i := 0; i < total; i++ {
		due := time.Duration(i) * time.Second / time.Duration(fps)
		t0 := time.Now()
		tex := textures[i%len(textures)]
		if load == 0 {
			if err := upload(tex); err != nil {
				t.Fatal(err)
			}
		}
		source := time.Since(t0)
		if pace {
			time.Sleep(time.Until(start.Add(due)))
		}
		blocked := !enc.ready()
		for !enc.ready() {
			select {
			case <-enc.askedChan():
			case <-time.After(2 * time.Second):
				t.Fatalf("the encoder stopped asking for frames at %d: %v", i, enc.failed())
			}
		}
		submit := time.Since(start)
		if err := enc.encode(tex, due, i == 0 || (every > 0 && i%every == 0)); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		rows[i].due, rows[i].source, rows[i].submit, rows[i].blocked, rows[i].inFlight = due, source, submit, blocked, nvOutputBuffers-len(enc.free)
		mu.Unlock()
	}
	enc.drain(2 * time.Second)
	mu.Lock()
	defer mu.Unlock()
	if n != total {
		t.Fatalf("%d frames in, %d out", total, n)
	}
	s := summarizeTiming(rows)
	t.Logf("TIMING %dx%d@%d load=%d pace=%v: %d frames, out %.1f fps, latency p50 %.1f p95 %.1f max %.1f ms, source p95 %.1f ms, late p95 %.1f ms, found full %d, in flight max %d",
		w, h, fps, load, pace, s.Frames, s.OutFPS, s.LatP50, s.LatP95, s.LatMax, s.SourceP95, s.LateP95, s.Blocked, s.InFlightMax)
}

func TestSummarizeTimingPipelineDelayIsNotLostThroughput(t *testing.T) {
	// 100 frames at 100 fps, each out 30 ms after it went in: three frames inside, none blocked, 100 fps out
	var rows []frameTiming
	for i := 0; i < 100; i++ {
		at := time.Duration(i) * 10 * time.Millisecond
		rows = append(rows, frameTiming{due: at, submit: at, out: at + 30*time.Millisecond, inFlight: min(i+1, 3)})
	}
	s := summarizeTiming(rows)
	if s.Frames != 100 || s.Blocked != 0 || s.InFlightMax != 3 {
		t.Fatalf("%+v", s)
	}
	if s.OutFPS < 99.9 || s.OutFPS > 100.1 {
		t.Fatalf("out fps %v, want 100", s.OutFPS)
	}
	if s.LatP50 != 30 || s.LatP95 != 30 || s.LatMax != 30 || s.SourceP95 != 0 || s.LateP95 != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestSummarizeTimingSlowEncoder(t *testing.T) {
	// asked 100 fps, the encoder lets one out every 20 ms with a queue of two: half the rate, and frames find it full
	var rows []frameTiming
	for i := 0; i < 50; i++ {
		due := time.Duration(i) * 10 * time.Millisecond
		sub := time.Duration(i) * 20 * time.Millisecond
		rows = append(rows, frameTiming{due: due, submit: sub, out: sub + 40*time.Millisecond, blocked: i >= 2, inFlight: 2})
	}
	s := summarizeTiming(rows)
	if s.OutFPS < 49.9 || s.OutFPS > 50.1 {
		t.Fatalf("out fps %v, want 50", s.OutFPS)
	}
	if s.Blocked != 48 || s.LatP95 != 40 {
		t.Fatalf("%+v", s)
	}
}

func TestSummarizeTimingSlowSource(t *testing.T) {
	rows := []frameTiming{
		{due: 0, source: time.Millisecond, submit: 0, out: 5 * time.Millisecond, inFlight: 1},
		{due: 10 * time.Millisecond, source: 25 * time.Millisecond, submit: 35 * time.Millisecond, out: 40 * time.Millisecond, inFlight: 1},
	}
	if s := summarizeTiming(rows); s.SourceP95 != 25 || s.LateP95 != 25 {
		t.Fatalf("source %v late %v, want 25 and 25", s.SourceP95, s.LateP95)
	}
}

func TestSummarizeTimingTellsReadyFromTakenAndKeepsTheTail(t *testing.T) {
	// 200 frames: ready 4 ms after they went in and out 2 ms later, but the last three ready after 300 ms
	var rows []frameTiming
	for i := 0; i < 200; i++ {
		at := time.Duration(i) * 10 * time.Millisecond
		ready := 4 * time.Millisecond
		if i >= 197 {
			ready = 300 * time.Millisecond
		}
		rows = append(rows, frameTiming{due: at, submit: at, ready: at + ready, out: at + ready + 2*time.Millisecond, inFlight: 1})
	}
	s := summarizeTiming(rows)
	if s.ReadyP50 != 4 || s.ReadyP95 != 4 || s.ReadyP99 != 300 {
		t.Fatalf("ready p50 %v p95 %v p99 %v, want 4, 4 and 300", s.ReadyP50, s.ReadyP95, s.ReadyP99)
	}
	if s.LatP50 != 6 || s.LatP99 != 302 {
		t.Fatalf("out p50 %v p99 %v, want 6 and 302", s.LatP50, s.LatP99)
	}
}
