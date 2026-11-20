//go:build windows

package nativecap

import (
	"errors"
	"time"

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
	return false, nil
}

// borderlessGate asks the system whether captures may go without the yellow frame, and remembers
// only a yes. A refusal is asked again, but not more often than borderlessRetry.
type borderlessGate struct {
	ask func() bool
	now func() time.Time
}

// borderlessRetry is the least time between two asks after a refusal.
const borderlessRetry = 30 * time.Second

// allowed reports whether the frame may be turned off now.
func (g *borderlessGate) allowed() bool { return false }
