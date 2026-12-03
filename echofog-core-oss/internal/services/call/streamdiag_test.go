package call

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/media"
)

// STREAM-METRICS-1a: why the stream's rate is what it is could not be read anywhere. The
// regulator's decision is in the stream's statistics every second, and each cut and change of state
// is a line of its own at once.

// logsOf takes the rig's log lines from here on.
func logsOf(rg *rateRig) *bytes.Buffer {
	out := &bytes.Buffer{}
	rg.cm.logger = slog.New(slog.NewTextHandler(out, nil))
	return out
}

func loggedRig(t *testing.T) (*rateRig, *bytes.Buffer) {
	rg := newRateRig(t)
	out := &bytes.Buffer{}
	rg.cm.logger = slog.New(slog.NewTextHandler(out, nil))
	return rg, out
}

func regulator(rg *rateRig) RegulatorDiag {
	d := rg.cm.regulatorDiagLocked(rg.room)
	require.NotNil(rg.t, d)
	return *d
}

// streamEvents are the "Stream event" lines of a kind.
func streamEvents(out *bytes.Buffer, kind string) (lines []string) {
	for _, l := range strings.Split(out.String(), "\n") {
		if strings.Contains(l, `msg="Stream event"`) && strings.Contains(l, "event="+kind+" ") {
			lines = append(lines, l)
		}
	}
	return lines
}

func TestStreamDiagTellsTheRegulatorsDecision(t *testing.T) {
	rg, out := loggedRig(t)
	for range 6 {
		rg.clean(11000)
	}
	d := regulator(rg)
	assert.Equal(t, rigPreset, d.TargetKbps)
	assert.Equal(t, rigPreset, d.PresetKbps)
	assert.InDelta(t, 11000, d.EncOutKbps, 50)
	assert.Equal(t, 1, d.Viewers)
	assert.Equal(t, "hold", d.State, "at the preset there is nothing to climb")
	assert.Empty(t, d.CutReason)
	assert.False(t, d.AppLimited)

	out.Reset()
	rate := rg.tick(11000, media.Feedback{Level: media.PathHeavy, Kbps: rg.arrives(11000), Loss: 0.12, DelayMs: 5})
	d = regulator(rg)
	assert.Equal(t, int(rate), d.TargetKbps)
	assert.Equal(t, "backoff", d.State)
	assert.Equal(t, "loss", d.CutReason)
	assert.Equal(t, int(media.PathHeavy), d.Step)
	lines := streamEvents(out, "regulator")
	require.Len(t, lines, 1, out.String())
	for _, want := range []string{"reason=loss", "state=backoff", "from_kbps=12000", "viewer_loss=12", "viewer_delay_ms=5", "step=3"} {
		assert.Contains(t, lines[0], want)
	}
	// the cut is told once: the next second without one has no reason
	assert.Empty(t, regulator(rg).CutReason)
}

func TestStreamDiagNamesWhyTheRateWasCut(t *testing.T) {
	t.Run("delay", func(t *testing.T) {
		rg, _ := loggedRig(t)
		for range 6 {
			rg.clean(12000)
		}
		rg.tick(12000, media.Feedback{Level: media.PathMild, Kbps: rg.arrives(12000), DelayMs: 150})
		assert.Equal(t, "delay", regulator(rg).CutReason)
	})
	t.Run("carried", func(t *testing.T) {
		rg, _ := loggedRig(t)
		for range 6 {
			rg.clean(11000)
		}
		for range rateCarriedOf {
			rg.tick(11000, media.Feedback{Level: media.PathHold, Kbps: rg.arrives(6000), DelayMs: 186})
		}
		d := regulator(rg)
		assert.Equal(t, "carried", d.CutReason)
		assert.InDelta(t, 6000, d.CarriedKbps, 100)
	})
	t.Run("queue", func(t *testing.T) {
		rg, _ := loggedRig(t)
		var dropped uint64
		rg.room.pressure = func() (uint64, int) { return dropped, 0 }
		rg.clean(11000)
		dropped += floodDrops
		rg.clean(11000)
		assert.Equal(t, "queue", regulator(rg).CutReason)
	})
}

func TestStreamDiagTellsAStillScreenAndTheWayBack(t *testing.T) {
	rg, out := loggedRig(t)
	for range 6 {
		rg.clean(400)
	}
	assert.True(t, regulator(rg).AppLimited)

	rate := float64(rigPreset)
	for i := 0; i < 400 && rate > 700; i++ {
		rate = rg.tick(rate, media.Feedback{Level: media.PathMild, Kbps: rg.arrives(0.93 * rate), Loss: 0.07, DelayMs: 5})
	}
	out.Reset()
	var states []string
	for range rateCleanRun + 1 {
		rate = rg.clean(rate)
		states = append(states, regulator(rg).State)
	}
	// the way back is quick (the probe after a stall): the rate may be at the preset, and hold, before the last tick
	assert.Contains(t, states, "recover")
	assert.NotEmpty(t, streamEvents(out, "regulator"), "a change of state is a line at once")
}

func TestStreamEventsTellKeyframesAndViewers(t *testing.T) {
	rg, out := loggedRig(t)
	rg.clean(11000)
	require.Len(t, streamEvents(out, "viewer"), 1, out.String())
	assert.Contains(t, streamEvents(out, "viewer")[0], "action=join")

	out.Reset()
	rg.cm.serveKeyframeLocked(rg.room, "s", "screen", rg.now, keyframeForViewer)
	rg.cm.pending = nil
	require.Len(t, streamEvents(out, "keyframe"), 1, out.String())
	assert.Contains(t, streamEvents(out, "keyframe")[0], "reason=viewer")
}
