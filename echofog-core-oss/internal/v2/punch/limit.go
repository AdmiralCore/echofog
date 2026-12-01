package punch

import (
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
)

const (
	// MaxAttemptsPerTarget is how many attempts one target IP gets from a node in an hour
	// (services.md §6.4 step 8).
	MaxAttemptsPerTarget = 4
	targetWindow         = time.Hour
	// maxBudgetTargets bounds the addresses remembered.
	maxBudgetTargets = 4096
)

// TargetBudget counts the attempts a node makes at each target IP, for all its sessions together. It
// bounds what a relay that lies in PEER_ADDR, or a peer, can make the node send to one address.
type TargetBudget struct {
	clock carrier.Clock

	mu   sync.Mutex
	made map[netip.Addr][]time.Time // the attempts of the last hour, oldest first
}

// NewTargetBudget returns an empty budget; a nil clock is the system clock.
func NewTargetBudget(clock carrier.Clock) *TargetBudget {
	return &TargetBudget{clock: clock, made: map[netip.Addr][]time.Time{}}
}

func (b *TargetBudget) now() time.Time {
	if b.clock == nil {
		return time.Now()
	}
	return b.clock.Now()
}

// recent drops the attempts that left the window.
func recent(at []time.Time, now time.Time) []time.Time {
	return slices.DeleteFunc(at, func(t time.Time) bool { return now.Sub(t) >= targetWindow })
}

// Take counts one attempt at ip and reports whether it may be made. A table full of addresses still
// inside their hour takes no new one: refused, not let through uncounted.
func (b *TargetBudget) Take(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	at, known := b.made[ip]
	at = recent(at, now)
	if len(at) >= MaxAttemptsPerTarget {
		b.made[ip] = at
		return false
	}
	if !known && len(b.made) >= maxBudgetTargets {
		for other, times := range b.made {
			if times = recent(times, now); len(times) == 0 {
				delete(b.made, other)
			} else {
				b.made[other] = times
			}
		}
		if len(b.made) >= maxBudgetTargets {
			return false
		}
	}
	b.made[ip] = append(at, now)
	return true
}

// affordable counts one attempt against every IP among targets and returns the targets whose IP had
// one left. Several ports of one IP are one attempt at it.
func (b *TargetBudget) affordable(targets []netip.AddrPort) []netip.AddrPort {
	asked := map[netip.Addr]bool{}
	var out []netip.AddrPort
	for _, t := range targets {
		ip := t.Addr().Unmap()
		ok, seen := asked[ip]
		if !seen {
			ok = b.Take(ip)
			asked[ip] = ok
		}
		if ok {
			out = append(out, t)
		}
	}
	return out
}
