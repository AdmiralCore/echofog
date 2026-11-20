//go:build windows

package nativecap

import (
	"os"
	"strconv"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TestSourceGoneProbe records what the capture of a window returns after the window is closed:
// TryGetNextFrame's HRESULT or an empty frame, and how soon checkSource sees it. Close the window
// (or kill its process) while it runs.
//
//	ECHOFOG_SOURCE_PROBE_HWND=<decimal HWND> go test -run TestSourceGoneProbe -v ./internal/nativecap/
func TestSourceGoneProbe(t *testing.T) {
	v := os.Getenv("ECHOFOG_SOURCE_PROBE_HWND")
	if v == "" {
		t.Skip("set ECHOFOG_SOURCE_PROBE_HWND to a window handle")
	}
	h, _ := strconv.ParseUint(v, 10, 64)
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
	tg := captureTarget{hwnd: windows.HWND(h)}
	c, err := newWGCCapture(d, tg, false, time.Millisecond, poolBuffers)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	start := time.Now()
	var seen time.Duration
	for time.Since(start) < 12*time.Second {
		var frame unsafe.Pointer
		hr := comCall(c.pool, poolTryGetNextFrame, uintptr(unsafe.Pointer(&frame)))
		if frame != nil {
			closeObject(frame)
			release(frame)
		}
		_, err := checkSource(tg, systemProbes)
		if err != nil && seen == 0 {
			seen = time.Since(start)
			t.Logf("checkSource: %v at %v", err, seen)
		}
		if err != nil {
			t.Logf("TryGetNextFrame after the window is gone: hr=0x%08x frame=%v", uint32(hr), frame != nil)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the window was not closed in 12 s")
}
