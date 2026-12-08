//go:build unix

package relay

import (
	"syscall"
	"time"
)

// systemProbe is the machine the relay runs on.
type systemProbe struct{}

func (systemProbe) CPU() (time.Duration, bool) {
	var u syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &u); err != nil {
		return 0, false
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano()), true
}
