//go:build !windows

package main

import (
	"errors"
	"time"
)

// Elsewhere the app knows neither the idle time, nor the lock of the system, nor its sleep yet: the auto-lock does
// not fire there until they are wired.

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
