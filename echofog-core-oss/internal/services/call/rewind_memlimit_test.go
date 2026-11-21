//go:build !android && !ios

package call

import (
	"math"
	"runtime/debug"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/rewind"
	"github.com/echofog/echofog-core/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// freshLimit gives a test a process with no memory limit and gives the old one back after it.
func freshLimit(t *testing.T) {
	t.Helper()
	old := debug.SetMemoryLimit(math.MaxInt64)
	memLimit.mu.Lock()
	oldMine := memLimit.mine
	memLimit.mine = 0
	memLimit.mu.Unlock()
	t.Setenv("GOMEMLIMIT", "")
	t.Cleanup(func() {
		debug.SetMemoryLimit(old)
		memLimit.mu.Lock()
		memLimit.mine = oldMine
		memLimit.mu.Unlock()
	})
}

// STREAM-INV-6: the viewer's RSS settled at 540 MB for 250 MB alive, the collector's slack above the
// rewind rings (200 MB by design). The process gets a soft limit of the rings plus a headroom.
func TestRewindMemoryLimit_IsTheRingsBudgetPlusTheHeadroom(t *testing.T) {
	freshLimit(t)
	applyRewindMemoryLimit(400 << 20)
	assert.EqualValues(t, 400<<20+rewindMemoryHeadroom, debug.SetMemoryLimit(-1))
	applyRewindMemoryLimit(300 << 20) // the app lowered the budget
	assert.EqualValues(t, 300<<20+rewindMemoryHeadroom, debug.SetMemoryLimit(-1))
}

// INV-6b (З2): a budget of zero or a tiny one would bring the limit down to the bare headroom, and
// the collector of the whole process would run at its limit. The limit never goes below the one
// of the default rings.
func TestRewindMemoryLimit_NeverGoesBelowTheDefaultRings(t *testing.T) {
	floor := int64(rewind.DefaultBudget) + rewindMemoryHeadroom
	for _, budget := range []int{0, -1, 1, 40 << 20, rewind.DefaultBudget - 1} {
		freshLimit(t)
		applyRewindMemoryLimit(400 << 20)
		applyRewindMemoryLimit(budget)
		assert.EqualValues(t, floor, debug.SetMemoryLimit(-1), "budget %d", budget)
	}
}

// INV-6b: the desktop badger block caches (one per open database) live in the Go heap; they must
// fit in the headroom next to the rest of the node (about 54 MB alive outside the rings on a 2K144
// viewer, STREAM-INV-6), with room left for the garbage between two collections.
func TestRewindMemoryLimit_HeadroomHoldsTheBlockCaches(t *testing.T) {
	const restOfTheNode = 54 << 20
	caches := storage.DesktopDatabases * storage.DesktopBlockCacheSize
	assert.LessOrEqual(t, caches+restOfTheNode, rewindMemoryHeadroom*3/4)
}

func TestRewindMemoryLimit_LeavesALimitSomebodyElseChoseAlone(t *testing.T) {
	freshLimit(t)
	debug.SetMemoryLimit(777 << 20)
	applyRewindMemoryLimit(200 << 20)
	assert.EqualValues(t, 777<<20, debug.SetMemoryLimit(-1))
}

func TestRewindMemoryLimit_LeavesGOMEMLIMITAlone(t *testing.T) {
	freshLimit(t)
	t.Setenv("GOMEMLIMIT", "900MiB")
	applyRewindMemoryLimit(200 << 20)
	assert.EqualValues(t, math.MaxInt64, debug.SetMemoryLimit(-1), "the runtime reads the variable at start; this package adds nothing")
}

// The first ring of a room sets the limit; the app changing the budget moves it.
func TestRewindMemoryLimit_IsSetWhenTheFirstRingIsMadeAndFollowsTheBudget(t *testing.T) {
	freshLimit(t)
	h := newRewindHub(time.Now, rewindConfig{budget: 250 << 20, clipMax: 1 << 20, clipDir: t.TempDir()})
	assert.EqualValues(t, math.MaxInt64, debug.SetMemoryLimit(-1), "no ring, no limit")
	h.mu.Lock()
	require.NotNil(t, h.streamLocked("s", [32]byte{1}))
	h.mu.Unlock()
	assert.EqualValues(t, 250<<20+rewindMemoryHeadroom, debug.SetMemoryLimit(-1))

	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	cm := nodes[0].cm
	cm.mu.Lock()
	room := cm.activeRoom
	room.rewind = h
	cm.mu.Unlock()
	cm.SetRewindBudget(300 << 20)
	assert.EqualValues(t, 300<<20+rewindMemoryHeadroom, debug.SetMemoryLimit(-1))
	cm.SetRewindBudget(0) // INV-6b (З2): the live rings get nothing, the limit stays at the floor
	assert.EqualValues(t, rewind.DefaultBudget+rewindMemoryHeadroom, debug.SetMemoryLimit(-1))
}
