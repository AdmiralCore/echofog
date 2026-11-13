package call

import (
	"testing"

	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The bitrate a stream's stats name is the bitrate its encoder has. The encoder has the preset from
// the moment the stream starts (the desktop's own capture opens at it, and the rate control's first
// step is that same preset), while the control only takes a step once per its window. Before that
// step the stats must name the preset, not a zero the encoder never had, and the path panel, which
// already answers with the preset before the first step, must agree with them.
func TestRoom_StreamStatsNameThePresetBeforeTheFirstRateTick(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	b := nodes[0]
	q, err := tree.QualityByID("2160p60")
	require.NoError(t, err)
	require.NoError(t, b.cm.StartStream("s", "screen", q))

	d, ok := b.cm.StreamDiag("s")
	require.True(t, ok)
	assert.Equal(t, q.BitrateKbps, d.SendKbps, "the stream's stats name the preset its encoder started with")

	kbps, preset := b.cm.SendRate()
	assert.Equal(t, q.BitrateKbps, preset)
	assert.Equal(t, preset, kbps, "the path panel and the stream's stats agree before the first tick")
}
