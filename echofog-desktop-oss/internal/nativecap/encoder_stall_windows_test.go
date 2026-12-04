//go:build windows

package nativecap

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"
)

// stalledEncoder never asks for a frame, as an encoder held up for longer than the bench waits.
type stalledEncoder struct{ asked chan struct{} }

func (stalledEncoder) ready() bool                                      { return false }
func (stalledEncoder) encode(unsafe.Pointer, time.Duration, bool) error { return nil }
func (stalledEncoder) setBitrate(uint32)                                {}
func (stalledEncoder) drain(time.Duration)                              {}
func (stalledEncoder) close()                                           {}
func (stalledEncoder) failed() error                                    { return nil }
func (e stalledEncoder) askedChan() <-chan struct{}                     { return e.asked }
func (stalledEncoder) rateBps() uint64                                  { return 0 }
func (stalledEncoder) label() string                                    { return "stalled" }
func (stalledEncoder) layerCount() int                                  { return 1 }

// An encoder that stops asking for frames ends the bench with that error: ffmpeg, which still has frames to
// write into a pipe nobody reads, does not hold it.
func TestEncodeClipReturnsWhenTheEncoderStopsAsking(t *testing.T) {
	clip := filepath.Join(t.TempDir(), "clip.mkv")
	if msg, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=640x360:rate=60",
		"-frames:v", "120", "-c:v", "mpeg4", clip).CombinedOutput(); err != nil {
		t.Skipf("no ffmpeg: %v: %s", err, msg)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := encodeClipWith(clip, 640, 360, 60, 0, false,
			func(*device, func(encodedFrame)) (frameEncoder, error) {
				return stalledEncoder{asked: make(chan struct{})}, nil
			}, func(encodedFrame) {})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "stopped asking for frames at frame 0") {
			t.Fatalf("the bench ended with %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the bench does not return when the encoder stops asking for frames")
	}
}
