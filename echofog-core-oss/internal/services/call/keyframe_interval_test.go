//go:build !android && !ios

package call

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// PIC-KF-1: the key picture the source asks of its own encoder for a viewer's rewind buffer comes every 10 s,
// counted from the last key picture made for any reason, and not while the rate control is cutting
// (at most 30 s after the last one).

type kfRig struct {
	b, w *testNode
	clk  *rwClock
	enc  *rwEncoder
}

func newKFRig(t *testing.T) *kfRig {
	t.Helper()
	m := newMesh()
	// the clock is the broadcaster's from before it joins, and shows the real time until the room is set up
	clk := &rwClock{}
	nodes, _ := newRoomWith(t, m, 2, func(i int, cm *CallManager) {
		if i == 1 {
			cm.now = clk.now
		}
	})
	r := &kfRig{b: nodes[1], w: nodes[0], clk: clk}
	r.enc = &rwEncoder{clk: r.clk.now}
	r.b.cm.SetLocalEncoder("screen", r.enc)
	q, _ := tree.QualityByID("1080p60")
	require.NoError(t, r.b.cm.StartStream("s", "screen", q))
	require.NoError(t, r.w.cm.WatchStream("s"))
	require.Eventually(t, func() bool {
		sm, ok := r.b.cm.StreamTree("s")
		return ok && len(sm.DistributionTree[r.b.id]) > 0
	}, testutil.Slow(5*time.Second), 20*time.Millisecond)
	// from here on only the test ticks, and the viewer asks only through viewerAsks: the room loops, on the real
	// clock, would ask for key pictures too, and so would a request of the viewer still going over the mesh
	m.kill(r.w.id)
	holdTicks(t, m, nodes...)
	r.clk.freeze()
	return r
}

func (r *kfRig) tick() {
	r.b.cm.mu.Lock()
	r.b.cm.clipKeyframesLocked(r.b.cm.activeRoom, r.clk.now())
	r.b.cm.unlockAndFlush()
}

// run ticks every 100 ms for d
func (r *kfRig) run(d time.Duration) {
	for el := time.Duration(0); el < d; el += 100 * time.Millisecond {
		r.tick()
		r.clk.advance(100 * time.Millisecond)
	}
}

// settle runs until the first periodic key picture is made, and returns the count then
func (r *kfRig) settle() int {
	r.clk.advance(11 * time.Second)
	r.tick()
	r.clk.advance(100 * time.Millisecond)
	return r.enc.count()
}

func (r *kfRig) viewerAsks() {
	r.b.cm.mu.Lock()
	r.b.cm.handleKeyframeRequestLocked(r.b.cm.activeRoom, r.w.id, "s", r.clk.now())
	r.b.cm.unlockAndFlush()
	serveGathered(r.b.cm)
}

func (r *kfRig) setRate(kbpsOfPreset float64, state string) {
	r.b.cm.mu.Lock()
	_, preset := r.b.cm.sendRateLocked(r.b.cm.activeRoom)
	r.b.cm.activeRoom.sendRate.kbps = kbpsOfPreset * float64(preset)
	r.b.cm.activeRoom.sendRate.state = state
	r.b.cm.mu.Unlock()
}

func TestKeyframeInterval_OneViewerSixtySecondsAtMostSevenRequests(t *testing.T) {
	r := newKFRig(t)
	base := r.enc.count()
	r.run(60 * time.Second)
	got := r.enc.count() - base
	assert.GreaterOrEqual(t, got, 5, "about one every ten seconds")
	assert.LessOrEqual(t, got, 7, "never faster: 60 s hold at most 7 (it was 30 at two seconds)")
	assert.GreaterOrEqual(t, r.enc.minGapAfter(base), 10*time.Second-10*time.Millisecond, "the periodic requests are ten seconds apart")
}

func TestKeyframeInterval_AViewersKeyPictureMovesTheNextOne(t *testing.T) {
	r := newKFRig(t)
	n0 := r.settle() // a periodic one just went out
	r.run(9 * time.Second)
	require.Equal(t, n0, r.enc.count(), "nothing before ten seconds")
	r.viewerAsks() // 9 s after the last
	require.Equal(t, n0+1, r.enc.count(), "the viewer's request was served")
	r.run(9 * time.Second) // to 18 s
	assert.Equal(t, n0+1, r.enc.count(), "the periodic one counts from the viewer's: not at 10 s")
	r.run(2 * time.Second) // to 20 s
	assert.Equal(t, n0+2, r.enc.count(), "it comes ten seconds after the viewer's, at about the 19th")
}

func TestKeyframeInterval_NoRequestsWhileTheRateControlCutsUntilThirtySeconds(t *testing.T) {
	for name, set := range map[string]func(*kfRig){
		"backoff":     func(r *kfRig) { r.setRate(1, stateBackoff) },
		"under 85 %":  func(r *kfRig) { r.setRate(0.8, stateHold) },
		"cut at once": func(r *kfRig) { r.setRate(0.5, stateBackoff) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newKFRig(t)
			n0 := r.settle()
			set(r)
			r.run(29 * time.Second)
			assert.Equal(t, n0, r.enc.count(), "no key picture while it cuts, though ten seconds are up")
			r.run(2 * time.Second)
			assert.Equal(t, n0+1, r.enc.count(), "after thirty seconds it goes out in any case")
			r.run(5 * time.Second)
			assert.Equal(t, n0+1, r.enc.count(), "and then the interval starts again")
		})
	}
}

func TestKeyframeInterval_ARateJustUnderThePresetIsNotACut(t *testing.T) {
	r := newKFRig(t)
	n0 := r.settle()
	r.setRate(0.9, stateHold)
	r.run(11 * time.Second)
	assert.Equal(t, n0+1, r.enc.count(), "0.9 of the ceiling is not under 0.85: ten seconds as usual")
}

func TestKeyframeInterval_BufferedOnlyAndTheClipBanDoesNotStopIt(t *testing.T) {
	r := newKFRig(t)
	r.settle()
	r.b.cm.SetClipsAllowed("s", false)
	base := r.enc.count()
	r.run(25 * time.Second)
	assert.GreaterOrEqual(t, r.enc.count()-base, 2, "a ban on clips does not stop the buffer, so the key pictures go on")
	r.b.cm.SetRewindEnabled("s", false)
	base = r.enc.count()
	r.run(25 * time.Second)
	assert.Equal(t, base, r.enc.count(), "a stream that is not buffered gets no periodic key pictures")
}
