//go:build windows

package nativecap

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"
)

// resizeStub is a running encoder that can, or cannot, take another size.
type resizeStub struct {
	stubEncoder
	takes           bool
	resized         []int
	drained, closed int
}

func (s *resizeStub) drain(time.Duration) { s.drained++ }
func (s *resizeStub) close()              { s.closed++ }
func (s *resizeStub) resize(w, h, fps, kbps, layers int) bool {
	s.resized = append(s.resized, w, h, fps)
	return s.takes
}

func TestSwitchEncoder(t *testing.T) {
	for _, c := range []struct {
		name, env     string
		takes, reused bool
		asked         bool
	}{
		{"off", "", true, false, false},
		{"driver takes it", "1", true, true, true},
		{"driver refuses", "1", false, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(ladderSwitch, c.env)
			s := &Stream{}
			old := &resizeStub{takes: c.takes}
			s.enc.Store(&encRef{old})
			next := &resizeStub{}
			var steps []string
			reused, err := s.switchEncoder(1280, 720, 60, 6000, 3,
				func() error {
					if old.drained == 0 {
						return errors.New("the frames were remade under a full encoder")
					}
					steps = append(steps, "remake")
					return nil
				},
				func() (frameEncoder, error) { steps = append(steps, "open"); return next, nil })
			if err != nil || reused != c.reused {
				t.Fatalf("reused %v, %v", reused, err)
			}
			if (len(old.resized) > 0) != c.asked {
				t.Fatalf("resize asked %v", old.resized)
			}
			want, cur, closed := "remake open", frameEncoder(next), 1
			if c.reused {
				want, cur, closed = "remake", old, 0
			}
			if got := strings.Join(steps, " "); got != want || s.cur() != cur || old.closed != closed {
				t.Fatalf("steps %q, closed %d", got, old.closed)
			}
			// a viewer needs a keyframe with the new size's parameter sets, however the size was changed
			if !s.wantKey.Load() {
				t.Fatal("no keyframe asked for after the change of level")
			}
		})
	}
}

// resizeRig is a real NVENC session fed with frames of its own size.
type resizeRig struct {
	d    *device
	s    *Stream
	conv *converter
	tex  [nvOutputBuffers]unsafe.Pointer
	mu   sync.Mutex
	out  []encodedFrame
	at   []time.Time
	pts  time.Duration
}

func (r *resizeRig) sink(f encodedFrame) {
	r.mu.Lock()
	r.out, r.at = append(r.out, f), append(r.at, time.Now())
	r.mu.Unlock()
}

func (r *resizeRig) frames(w, h int) error {
	for i := range r.tex {
		if r.tex[i] != nil {
			release(r.tex[i])
		}
		var err error
		if r.tex[i], err = r.d.texture(texture2DDesc{Width: uint32(w), Height: uint32(h), Format: dxgiFormatNV12, BindFlags: d3d11BindRenderTarget | d3d11BindVideoEncoder}); err != nil {
			return err
		}
	}
	if r.conv != nil {
		r.conv.close()
	}
	var err error
	r.conv, err = newConverter(r.d, 2560, 1440, uint32(w), uint32(h), false)
	return err
}

func (r *resizeRig) feed(t *testing.T, n int) {
	for i := range n {
		e := r.s.cur()
		for end := time.Now().Add(time.Second); !e.ready() && time.Now().Before(end); {
			time.Sleep(time.Millisecond)
		}
		r.pts += time.Second / 60
		if err := e.encode(r.tex[i%len(r.tex)], r.pts, r.s.wantKey.Swap(false)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second / 60)
	}
}

// A change of size on the real encoder: the session is kept, the first frame of the new size is a keyframe of that
// size, and it is out within two frame periods of the last one of the old size (E30-LADDER-1).
func TestNvencChangesSizeInOneSession(t *testing.T) {
	if err := Available(); err != nil {
		t.Skip(err)
	}
	t.Setenv(ladderSwitch, "1")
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
	if d.adapterVendor != nvidiaVendor {
		t.Skip("no NVIDIA card")
	}
	d.encMaxW, d.encMaxH = 1920, 1080
	r := &resizeRig{d: d, s: &Stream{}}
	r.s.bitrate.Store(8_000_000)
	// the stream opens a size down, as it may under a low rate, and still climbs in one session
	e, err := newEncoder(d, 1280, 720, 60, 8000, 3, r.sink)
	if err != nil {
		t.Fatal(err)
	}
	r.s.enc.Store(&encRef{e})
	defer func() { r.s.cur().drain(time.Second); r.s.cur().close() }()
	if err := r.frames(1280, 720); err != nil {
		t.Fatal(err)
	}
	r.feed(t, 60)
	for _, size := range [][2]int{{1920, 1080}, {1280, 720}, {1920, 1080}} {
		w, h := size[0], size[1]
		r.s.cur().drain(time.Second)
		r.mu.Lock()
		before := len(r.out)
		r.mu.Unlock()
		took := time.Now()
		var remade time.Duration
		reused, err := r.s.switchEncoder(w, h, 60, 8000, 3, func() error {
			from := time.Now()
			defer func() { remade = time.Since(from) }()
			return r.frames(w, h)
		},
			func() (frameEncoder, error) { return newEncoder(d, w, h, 60, 8000, 3, r.sink) })
		if err != nil {
			t.Fatal(err)
		}
		r.feed(t, 1)
		r.s.cur().drain(time.Second)
		r.mu.Lock()
		first, firstAt := r.out[before], r.at[before]
		r.mu.Unlock()
		gap := firstAt.Sub(took)
		t.Logf("to %dx%d: reused %v, %.1f ms to the first frame, %.1f of it the new frames and converter", w, h, reused, ms(gap), ms(remade))
		if !reused {
			t.Fatalf("to %dx%d: the driver did not keep the session", w, h)
		}
		if gap > 2*time.Second/60 {
			t.Fatalf("to %dx%d: %.1f ms without a frame, more than two periods", w, h, ms(gap))
		}
		if !first.keyframe {
			t.Fatalf("to %dx%d: the first frame is not a keyframe", w, h)
		}
		r.feed(t, 29)
		r.s.cur().drain(time.Second)
		r.mu.Lock()
		var stream []byte
		for _, f := range r.out[before:] {
			stream = append(stream, f.data...)
		}
		r.mu.Unlock()
		checkSize(t, stream, w, h)
	}
}

// checkSize decodes the stream with ffmpeg, where there is one, and compares the picture's size.
func checkSize(t *testing.T, stream []byte, w, h int) {
	t.Helper()
	probe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Log("no ffprobe: the picture's size is not checked")
		return
	}
	file := filepath.Join(t.TempDir(), "s.h264")
	if err := os.WriteFile(file, stream, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(probe, "-v", "error", "-count_frames", "-select_streams", "v:0", "-show_entries", "stream=width,height,nb_read_frames", "-of", "csv=p=0", file).CombinedOutput()
	if err != nil {
		t.Fatalf("ffprobe: %v: %s", err, out)
	}
	if got, want := strings.TrimSpace(string(out)), strings.Join([]string{strconv.Itoa(w), strconv.Itoa(h), "30"}, ","); got != want {
		t.Fatalf("decoded %q, want %q", got, want)
	}
}

// The running stream: the rate falls, the ladder takes it from 1080p60 to 720p30 (another size, frame rate and
// count of layers) and back, and frames keep coming, with the switch and without it.
func TestStreamLivesThroughChangesOfLevel(t *testing.T) {
	if err := Available(); err != nil {
		t.Skip(err)
	}
	for _, env := range []string{"1", ""} {
		t.Run("switch="+env, func(t *testing.T) {
			t.Setenv(ladderSwitch, env)
			changes := make(chan string, 16)
			s, err := Start(Options{Source: "monitor:0", Width: 1920, Height: 1080, FPS: 60, BitrateKbps: 12000, Levels: testPresets,
				Publish: func([]byte) {},
				OnEnd:   func(err error) { t.Errorf("the stream ended by itself: %v", err) },
				OnLevel: func(l Level, why string) { changes <- fmt.Sprintf("%dx%d@%d %s", l.Width, l.Height, l.FPS, why) }})
			if err != nil {
				t.Skip(err)
			}
			defer s.Stop()
			if !strings.Contains(s.Stats().Encoder, "NVENC") {
				t.Skip("no NVENC: " + s.Stats().Encoder)
			}
			change := func(kbps int, size string, within time.Duration) {
				t.Helper()
				s.SetBitrate(uint64(kbps) * 1000)
				select {
				case got := <-changes:
					t.Log(got)
					if !strings.HasPrefix(got, size) {
						t.Fatalf("changed to %q, want %s", got, size)
					}
				case <-time.After(within):
					t.Fatalf("no change to %s within %v: %+v", size, within, s.Stats())
				}
				encoded := s.Stats().Encoded
				time.Sleep(1500 * time.Millisecond)
				st := s.Stats()
				if st.Encoded <= encoded+3 {
					time.Sleep(100 * time.Millisecond) // OnEnd runs on its own goroutine
					t.Fatalf("after the change to %s: %d frames then, now %+v", size, encoded, st)
				}
				select {
				case <-s.Done():
					t.Fatal("the stream ended")
				default:
				}
			}
			time.Sleep(3 * time.Second)
			change(3000, "1280x720@30", 6*time.Second)
			change(12000, "1920x1080@60", 20*time.Second)
		})
	}
}
