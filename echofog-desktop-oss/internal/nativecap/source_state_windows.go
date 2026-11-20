//go:build windows

package nativecap

import (
	"errors"
	"slices"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The reasons a stream ends because its source went away; the app shows a notice by the words in them.
var (
	errWindowClosed = errors.New("the shared window was closed")
	errMonitorGone  = errors.New("the shared monitor was disconnected")
)

// sourceProbes is what the once-a-second check asks the system, as functions so a test can stand in
// for a monitor being unplugged or a window being closed.
type sourceProbes struct {
	windowAlive  func(windows.HWND) bool
	minimized    func(windows.HWND) bool
	monitorAlive func(uintptr) bool
}

// checkSource looks at the captured window or monitor: err is set when it is gone for good, minimized
// when a window is still there but shows no picture (it is not an end: the window may come back).
func checkSource(tg captureTarget, p sourceProbes) (minimized bool, err error) {
	if tg.hwnd != 0 {
		if !p.windowAlive(tg.hwnd) {
			return false, errWindowClosed
		}
		return p.minimized(tg.hwnd), nil
	}
	if !p.monitorAlive(tg.monitor) {
		return false, errMonitorGone
	}
	return false, nil
}

// systemProbes asks Windows. A monitor is there while it is in the enumeration and the system still
// knows its handle (an unplugged or disabled one drops out of both).
var systemProbes = sourceProbes{
	windowAlive: windows.IsWindow,
	minimized: func(h windows.HWND) bool {
		r, _, _ := procIsIconic.Call(uintptr(h))
		return r != 0
	},
	monitorAlive: func(hmon uintptr) bool {
		mi := monitorInfo{Size: uint32(unsafe.Sizeof(monitorInfo{}))}
		if r, _, _ := procGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi))); r == 0 {
			return false
		}
		return slices.Contains(monitors(), hmon)
	},
}

// borderlessGate asks the system whether captures may go without the yellow frame, and remembers
// only a yes. A refusal is asked again, but not more often than borderlessRetry.
type borderlessGate struct {
	ask func() bool
	now func() time.Time

	mu      sync.Mutex
	yes     bool
	refused time.Time // when the last refusal came
}

// borderlessRetry is the least time between two asks after a refusal.
const borderlessRetry = 30 * time.Second

// allowed reports whether the frame may be turned off now.
func (g *borderlessGate) allowed() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.yes {
		return true
	}
	if !g.refused.IsZero() && g.now().Sub(g.refused) < borderlessRetry {
		return false
	}
	if g.ask() {
		g.yes = true
		return true
	}
	g.refused = g.now()
	return false
}
