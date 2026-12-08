//go:build !unix && !windows

package call

import "time"

// processCPU is not known on this platform.
func processCPU() (time.Duration, bool) { return 0, false }
