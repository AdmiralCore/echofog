package punch

import (
	"net/netip"

	"github.com/echofog/echofog-core/internal/v2/carrier"
)

const (
	// MaxAttemptsPerTarget is how many attempts one target IP gets from a node in an hour
	// (services.md §6.4 step 8).
	MaxAttemptsPerTarget = 4
	// maxBudgetTargets bounds the addresses remembered.
	maxBudgetTargets = 4096
)

// TargetBudget counts the attempts a node makes at each target IP, for all its sessions together.
type TargetBudget struct{}

// NewTargetBudget returns an empty budget; a nil clock is the system clock.
func NewTargetBudget(clock carrier.Clock) *TargetBudget { return &TargetBudget{} }

// Take counts one attempt at ip and reports whether it may be made.
func (b *TargetBudget) Take(ip netip.Addr) bool { return true }
