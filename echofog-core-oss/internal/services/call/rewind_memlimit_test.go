//go:build !android && !ios

package call

import (
	"math"
	"runtime/debug"
	"testing"
	"time"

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
	applyRewindMemoryLimit(200 << 20)
	assert.EqualValues(t, 200<<20+rewindMemoryHeadroom, debug.SetMemoryLimit(-1))
	applyRewindMemoryLimit(100 << 20) // the app lowered the budget
	assert.EqualValues(t, 100<<20+rewindMemoryHeadroom, debug.SetMemoryLimit(-1))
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
	h := newRewindHub(time.Now, rewindConfig{budget: 50 << 20, clipMax: 1 << 20, clipDir: t.TempDir()})
	assert.EqualValues(t, math.MaxInt64, debug.SetMemoryLimit(-1), "no ring, no limit")
	h.mu.Lock()
	require.NotNil(t, h.streamLocked("s", [32]byte{1}))
	h.mu.Unlock()
	assert.EqualValues(t, 50<<20+rewindMemoryHeadroom, debug.SetMemoryLimit(-1))

	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	cm := nodes[0].cm
	cm.mu.Lock()
	room := cm.activeRoom
	room.rewind = h
	cm.mu.Unlock()
	cm.SetRewindBudget(80 << 20)
	assert.EqualValues(t, 80<<20+rewindMemoryHeadroom, debug.SetMemoryLimit(-1))
}
