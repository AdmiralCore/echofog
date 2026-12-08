//go:build windows

package nativecap

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePrio stands for Windows: it writes down what was asked and refuses it all when told to.
type fakePrio struct {
	mu     sync.Mutex
	asked  []string
	refuse bool
}

func (f *fakePrio) add(s string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, s)
	if f.refuse {
		return errors.New("access is denied")
	}
	return nil
}

func (f *fakePrio) list() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
}

func (f *fakePrio) count(s string) int {
	n := 0
	for _, a := range f.list() {
		if a == s {
			n++
		}
	}
	return n
}

func useFakePrio(t *testing.T, refuse bool) *fakePrio {
	t.Helper()
	f := &fakePrio{refuse: refuse}
	was := prioOS
	prioOS = prioCalls{
		gpuThread: func(_ *device, p int32) error { return f.add(fmt.Sprintf("gpu %d", p)) },
		processClass: func(c int32) (int32, error) {
			return 2, f.add(fmt.Sprintf("class %d", c))
		},
		mmcss: func(task string) (func(), error) {
			if err := f.add("mmcss " + task); err != nil {
				return nil, err
			}
			return func() { _ = f.add("revert " + task) }, nil
		},
	}
	forgetRefusals()
	t.Cleanup(func() { prioOS = was; forgetRefusals() })
	return f
}

func TestStreamPrioOffAsksNothing(t *testing.T) {
	for _, v := range []string{"", "0", "no"} {
		t.Setenv(streamPrioEnv, v)
		f := useFakePrio(t, false)
		raiseStreamGPU(&device{})()
		streamThread("Games")()
		if got := f.list(); len(got) != 0 {
			t.Fatalf("switch %q: asked %v", v, got)
		}
	}
}

func TestStreamPrioOnAsksAndTakesBack(t *testing.T) {
	t.Setenv(streamPrioEnv, "1")
	f := useFakePrio(t, false)
	restore := raiseStreamGPU(&device{})
	if got := f.list(); !slices.Equal(got, []string{"class 4", "gpu 7"}) {
		t.Fatalf("asked %v", got)
	}
	restore()
	if got := f.list(); !slices.Equal(got, []string{"class 4", "gpu 7", "class 2"}) {
		t.Fatalf("after the restore: %v", got)
	}
	f = useFakePrio(t, false)
	streamThread("Capture")()
	if got := f.list(); !slices.Equal(got, []string{"mmcss Capture", "revert Capture"}) {
		t.Fatalf("a thread: %v", got)
	}
}

// The class belongs to the process: of two streams the first raises it and the last one takes it back.
func TestStreamPrioClassIsTakenBackByTheLastStream(t *testing.T) {
	t.Setenv(streamPrioEnv, "1")
	f := useFakePrio(t, false)
	first := raiseStreamGPU(&device{})
	second := raiseStreamGPU(&device{})
	first()
	if n := f.count("class 2"); n != 0 {
		t.Fatalf("the class was taken back under a running stream: %v", f.list())
	}
	second()
	if f.count("class 4") != 1 || f.count("class 2") != 1 || f.count("gpu 7") != 2 {
		t.Fatalf("asked %v", f.list())
	}
}

func TestStreamPrioRefusalIsOneLine(t *testing.T) {
	t.Setenv(streamPrioEnv, "1")
	var log bytes.Buffer
	was := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(was) })
	f := useFakePrio(t, true)
	for range 3 {
		raiseStreamGPU(&device{})()
		streamThread("Games")()
	}
	if f.count("class 2") != 0 {
		t.Fatalf("a refused class was taken back: %v", f.list())
	}
	if n := strings.Count(log.String(), "stream priority refused"); n != 3 {
		t.Fatalf("%d lines for three kinds of refusal:\n%s", n, log.String())
	}
}

// The running stream asks for its priorities, and a refusal of every one of them does not stop it.
func TestStreamRunsWithItsPriorities(t *testing.T) {
	if err := Available(); err != nil {
		t.Skip(err)
	}
	for _, c := range []struct {
		name, value string
		refuse      bool
	}{{"off", "", false}, {"granted", "1", false}, {"refused", "1", true}} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(streamPrioEnv, c.value)
			f := useFakePrio(t, c.refuse)
			s, err := Start(Options{Source: "monitor:0", Width: 1280, Height: 720, FPS: 30, BitrateKbps: 4000, Publish: func([]byte) {}})
			if err != nil {
				t.Skip(err)
			}
			for end := time.Now().Add(3 * time.Second); s.Stats().Sent == 0 && time.Now().Before(end); {
				time.Sleep(20 * time.Millisecond)
			}
			sent := s.Stats().Sent
			s.Stop()
			if sent == 0 {
				t.Fatalf("nothing was sent; asked %v", f.list())
			}
			if c.value == "" {
				if got := f.list(); len(got) != 0 {
					t.Fatalf("switched off, asked %v", got)
				}
				return
			}
			// the capture loop, the encoder's output and the pacer
			if f.count("mmcss Capture") != 1 || f.count("mmcss Games") != 2 || f.count("gpu 7") != 1 || f.count("class 4") != 1 {
				t.Fatalf("asked %v", f.list())
			}
			reverts, classBack := 3, 1
			if c.refuse {
				reverts, classBack = 0, 0
			}
			if got := f.count("revert Capture") + f.count("revert Games"); got != reverts || f.count("class 2") != classBack {
				t.Fatalf("after Stop: %v", f.list())
			}
		})
	}
}

// forgetRefusals lets the next refusal of each kind be told again, and forgets who raised the class.
func forgetRefusals() {
	prioRefused.Clear()
	prioClass.Lock()
	prioClass.streams, prioClass.was = 0, 0
	prioClass.Unlock()
}
