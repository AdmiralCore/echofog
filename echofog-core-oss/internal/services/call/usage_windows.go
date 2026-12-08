package call

import (
	"syscall"
	"time"
)

// processCPU is the processor time the process has used.
func processCPU() (time.Duration, bool) {
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0, false
	}
	var created, exited, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(self, &created, &exited, &kernel, &user); err != nil {
		return 0, false
	}
	// a span of time in a Filetime counts hundreds of nanoseconds
	span := func(f syscall.Filetime) int64 { return int64(f.HighDateTime)<<32 | int64(f.LowDateTime) }
	return time.Duration((span(kernel) + span(user)) * 100), true
}
