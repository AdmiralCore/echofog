//go:build windows

package nativecap

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeLoopback is a capture that gives a packet of 480 frames of fill (1 for the first capture, 2
// for the reopened ones) per read until broken is set, then fails as a lost device does.
type fakeLoopback struct {
	fill   byte
	broken atomic.Bool
	closed atomic.Int32
}

func (f *fakeLoopback) read(ms uint32, onPCM func([]byte)) error {
	if f.broken.Load() {
		return &audioError{"GetNextPacketSize", audclntDeviceInvalidated}
	}
	time.Sleep(10 * time.Millisecond)
	pkt := make([]byte, 480*audioBytesPerFrame)
	for i := range pkt {
		pkt[i] = f.fill
	}
	onPCM(pkt)
	return nil
}

func (f *fakeLoopback) close() { f.closed.Add(1) }

// loopRig runs an audioLoop on fakes: opens fail failOpens times, then give fresh fakes.
type loopRig struct {
	mu        sync.Mutex
	opened    []*fakeLoopback
	opens     int
	failOpens int
	silent    int64     // frames of zeros passed
	sound     int64     // frames of 1s passed
	soundAt   time.Time // first frame of a reopened capture
	logs      []string
	stop      chan struct{}
	done      chan struct{}
}

func startRig(t *testing.T, failOpens int, backoff ...time.Duration) (*loopRig, *fakeLoopback) {
	t.Helper()
	r := &loopRig{failOpens: failOpens, stop: make(chan struct{}), done: make(chan struct{})}
	first := &fakeLoopback{fill: 1}
	r.opened = append(r.opened, first)
	l := &audioLoop{
		open: func() (loopback, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.opens++
			if r.opens <= r.failOpens {
				return nil, errors.New("no device yet")
			}
			f := &fakeLoopback{fill: 2}
			r.opened = append(r.opened, f)
			return f, nil
		},
		onPCM: func(pcm []byte) {
			r.mu.Lock()
			defer r.mu.Unlock()
			frames := int64(len(pcm) / audioBytesPerFrame)
			if pcm[0] == 0 {
				r.silent += frames
			} else {
				if pcm[0] == 2 && r.soundAt.IsZero() {
					r.soundAt = time.Now()
				}
				r.sound += frames
			}
		},
		stop:    r.stop,
		backoff: backoff,
		log: func(msg string, args ...any) {
			r.mu.Lock()
			r.logs = append(r.logs, fmt.Sprint(append([]any{msg}, args...)...))
			r.mu.Unlock()
		},
	}
	go func() { defer close(r.done); l.run(first) }()
	return r, first
}

func (r *loopRig) finish(t *testing.T) {
	t.Helper()
	close(r.stop)
	select {
	case <-r.done:
	case <-time.After(time.Second):
		t.Fatal("the loop did not end within 1 s of Stop")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, f := range r.opened {
		if n := f.closed.Load(); n != 1 {
			t.Errorf("capture %d closed %d times, want 1", i, n)
		}
	}
}

// A capture whose device went is opened again after the backoff, retried while opening fails; the
// gap is filled with as many frames of silence as time went by, and one line is logged.
func TestAudioLoopReopensAfterDeviceLoss(t *testing.T) {
	r, first := startRig(t, 2, 50*time.Millisecond, 100*time.Millisecond, 150*time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	broke := time.Now()
	first.broken.Store(true)
	deadline := time.Now().Add(2 * time.Second)
	for {
		r.mu.Lock()
		back := !r.soundAt.IsZero()
		r.mu.Unlock()
		if back {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the sound did not come back")
		}
		time.Sleep(5 * time.Millisecond)
	}
	r.mu.Lock()
	gap := r.soundAt.Sub(broke)
	silent, opens, logs := r.silent, r.opens, append([]string(nil), r.logs...)
	r.mu.Unlock()
	r.finish(t)

	// 50 + 100 + 150 ms of waiting: two failed opens, the third works
	if opens != 3 {
		t.Errorf("opened %d times, want 3", opens)
	}
	if gap < 300*time.Millisecond || gap > 600*time.Millisecond {
		t.Errorf("sound back after %v, want 300..600 ms", gap)
	}
	want := int64(gap) * AudioRate / int64(time.Second)
	if silent < want-AudioRate/50 || silent > want+AudioRate/100 {
		t.Errorf("%d frames of silence over a %v gap, want about %d", silent, gap, want)
	}
	if len(logs) != 1 {
		t.Fatalf("%d log lines, want 1: %q", len(logs), logs)
	}
	t.Logf("gap %v, silence %d frames, log: %s", gap, silent, logs[0])
}

// Stop while the device is gone ends the loop at once, with every capture closed and no log line.
func TestAudioLoopStopsWhileReopening(t *testing.T) {
	r, first := startRig(t, 1000, 20*time.Millisecond)
	first.broken.Store(true)
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	r.finish(t)
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Errorf("Stop took %v while reopening", d)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.logs) != 0 {
		t.Errorf("logged %q without a reconnect", r.logs)
	}
	if r.opens < 3 {
		t.Errorf("tried %d opens in 200 ms at a 20 ms backoff", r.opens)
	}
}

// The backoff keeps its last step: the tenth attempt waits as long as the third.
func TestAudioLoopBackoffRepeatsLastStep(t *testing.T) {
	r, first := startRig(t, 1000, time.Millisecond, 2*time.Millisecond, 40*time.Millisecond)
	first.broken.Store(true)
	time.Sleep(250 * time.Millisecond)
	r.finish(t)
	r.mu.Lock()
	defer r.mu.Unlock()
	// 1 + 2 ms, then 40 ms each: about 2 + 250/40 ≈ 8 attempts, not hundreds
	if r.opens < 4 || r.opens > 10 {
		t.Errorf("%d attempts in 250 ms, want 4..10", r.opens)
	}
}

// Stop while reading closes the one capture and logs nothing.
func TestAudioLoopStopsWhileReading(t *testing.T) {
	r, _ := startRig(t, 0, time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	r.finish(t)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.opens != 0 || len(r.logs) != 0 || r.sound == 0 {
		t.Errorf("opens %d, logs %q, sound %d frames", r.opens, r.logs, r.sound)
	}
}

func TestAudioErrorNamesDeviceInvalidated(t *testing.T) {
	for hr, want := range map[hresult]uint32{audclntDeviceInvalidated: 0x88890004, audclntServiceNotRunning: 0x88890010, audclntResourcesInvalidated: 0x88890026} {
		if uint32(hr) != want {
			t.Errorf("0x%x, the SDK says 0x%x", uint32(hr), want)
		}
	}
	if got := (&audioError{"GetNextPacketSize", audclntDeviceInvalidated}).Error(); got != "GetNextPacketSize: AUDCLNT_E_DEVICE_INVALIDATED" {
		t.Errorf("got %q", got)
	}
}
