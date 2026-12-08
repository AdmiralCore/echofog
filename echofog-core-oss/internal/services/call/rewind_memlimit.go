//go:build !android && !ios

package call

import (
	"math"
	"os"
	"runtime/debug"
	"sync"

	"github.com/echofog/echofog-core/internal/services/call/rewind"
)

// The rewind rings hold up to rewind.DefaultBudget (200 MB) by design: it is what going back in a
// stream is made of, not a leak (STREAM-INV-6: the pprof of a viewer of 2K144 shows 200 of 254 MB
// of the live heap in Ring.getChunk, the goroutines stay flat). What grew the process beyond that
// was the garbage collector's slack: with GOGC 100 the heap may reach twice the live one, so the
// viewer's RSS settled at 540 MB for 250 MB alive. A soft memory limit of the rings plus a
// headroom makes the collector work harder near the ceiling instead; the ring itself is not cut.

// rewindMemoryHeadroom is what the process may hold above the rings before the collector runs
// at its limit: the node's other heaps (reassembly, parity, the store) and the garbage between
// two collections. The desktop badger block caches (v1 node database and v2 store) are held to
// storage.DesktopBlockCacheSize each so that they fit here (INV-6b); badger's own default of
// 256 MiB per database would not.
const rewindMemoryHeadroom = 128 << 20

var memLimit struct {
	mu   sync.Mutex
	mine int64 // the limit this package set, 0 while it has not set one
}

// applyRewindMemoryLimit sets the soft memory limit of the process to the rings' budget plus the
// headroom. A limit somebody else chose (GOMEMLIMIT or another SetMemoryLimit) is left alone.
// A budget below rewind.DefaultBudget (zero included) counts as the default one: a smaller limit
// would make the collector of the whole process run at its limit for nothing (INV-6b).
func applyRewindMemoryLimit(budget int) {
	if budget < rewind.DefaultBudget {
		budget = rewind.DefaultBudget
	}
	memLimit.mu.Lock()
	defer memLimit.mu.Unlock()
	if os.Getenv("GOMEMLIMIT") != "" {
		return
	}
	cur := debug.SetMemoryLimit(-1)
	if cur != math.MaxInt64 && cur != memLimit.mine {
		return
	}
	want := int64(budget) + rewindMemoryHeadroom
	if want == cur {
		return
	}
	debug.SetMemoryLimit(want)
	memLimit.mine = want
}
