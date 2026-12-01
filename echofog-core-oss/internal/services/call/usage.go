package call

import "time"

// Usage is what the process takes of the machine.
type Usage struct {
	// CPUPct is the processor time since the sample before, in percent of one core, when HasCPU.
	CPUPct   float64
	HasCPU   bool
	MemBytes uint64 // memory the Go runtime holds
}

type usageMeter struct{}

func (u *usageMeter) sample(now time.Time) Usage { return Usage{} }
