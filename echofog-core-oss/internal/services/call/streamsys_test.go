package call

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// STREAM-METRICS-1a: the key pictures a viewer asks for, and what the process takes of the machine.

func TestStreamCountsKeyPictureRequests(t *testing.T) {
	rg, _ := loggedRig(t)
	room := rg.room
	room.watching["w"] = true
	parent := types.PeerID{9}
	require.True(t, room.StreamEngine.ApplyManifest(&tree.StreamManifest{StreamID: "w", Broadcaster: parent, Epoch: 1,
		Subscribers: []types.PeerID{rg.cm.selfID}, ParentMap: map[types.PeerID]types.PeerID{rg.cm.selfID: parent},
		DistributionTree: map[types.PeerID][]types.PeerID{parent: {rg.cm.selfID}}}))
	out := logsOf(rg)
	rg.cm.requestKeyframeLocked(room, "w", rg.now)
	rg.cm.requestKeyframeLocked(room, "w", rg.now.Add(time.Millisecond)) // merged into the first
	rg.cm.requestKeyframeLocked(room, "w", rg.now.Add(time.Minute))
	rg.cm.pending = nil
	assert.Equal(t, uint64(2), room.keyframesAsked["w"])
	require.Len(t, streamEvents(out, "keyframe-request"), 2, out.String())
}

func TestUsageTellsTheProcessCPUAndMemory(t *testing.T) {
	var u usageMeter
	first := u.sample(time.Now())
	assert.Greater(t, first.MemBytes, uint64(1<<20))
	start := time.Now()
	x := 0
	for time.Since(start) < 300*time.Millisecond { // one busy core
		x++
	}
	_ = x
	got := u.sample(time.Now())
	require.True(t, got.HasCPU, "a CPU share needs two samples")
	assert.Greater(t, got.CPUPct, 20.0, "percent of one core")
	assert.False(t, first.HasCPU)
}
