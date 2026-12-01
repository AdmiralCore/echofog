package call

import (
	"runtime/metrics"
	"sync"
	"time"
)

// Usage is what the process takes of the machine.
type Usage struct {
	// CPUPct is the processor time since the sample before, in percent of one core, when HasCPU.
	CPUPct   float64
	HasCPU   bool
	MemBytes uint64 // memory the Go runtime holds
}

// usageMinGap is the shortest time a processor share is worked out over: two tiles read the
// statistics at once, and a share over a millisecond tells nothing.
const usageMinGap = 250 * time.Millisecond

type usageMeter struct {
	mu   sync.Mutex
	at   time.Time
	cpu  time.Duration
	last Usage
}

func (u *usageMeter) sample(now time.Time) Usage {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.at.IsZero() && now.Sub(u.at) < usageMinGap {
		return u.last
	}
	held := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	metrics.Read(held)
	out := Usage{MemBytes: held[0].Value.Uint64() - held[1].Value.Uint64()}
	if cpu, ok := processCPU(); ok {
		if !u.at.IsZero() {
			out.CPUPct, out.HasCPU = float64(cpu-u.cpu)/float64(now.Sub(u.at))*100, true
		}
		u.at, u.cpu = now, cpu
	}
	u.last = out
	return out
}
