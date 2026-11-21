//go:build !windows

package main

import (
	"errors"
	"time"
)

// Elsewhere the app knows neither the idle time nor the lock of the system yet: the auto-lock waits for them, the
// sleep check (a jump of the clock) still works.

func systemIdle() time.Duration { return 0 }
func watchSystemLock()          {}
func systemLocked() bool        { return false }
func systemSlept() bool         { return false }

func defaultSetCaptureHidden(on bool) error {
	if !on {
		return nil
	}
	return errors.New("hiding the window from screen capture is not supported on this system")
}
