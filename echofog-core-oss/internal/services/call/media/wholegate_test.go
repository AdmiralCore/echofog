package media

import (
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// gateUnitRaw is one video unit of a layered stream as its viewer gets it.
type gateUnitRaw struct {
	raw        []byte
	frame, idx int
}

type gateViewer struct {
	v      *MediaDispatcher
	c      *mockConsumer
	losses atomic.Int32
	units  []gateUnitRaw
}

// viewerOfLayers is a broadcaster feeding one viewer: frames of an L1T3 stream, cut to maxCap, and
// the units they came as. The parities are kept back, so what a test loses stays lost.
func viewerOfLayers(t *testing.T, frames int, maxCap uint8) *gateViewer {
	t.Helper()
	return viewerOf(t, layeredFrames(t, frames), maxCap)
}

// viewerOf is viewerOfLayers for packets made by the test.
func viewerOf(t *testing.T, pkts [][]byte, maxCap uint8) *gateViewer {
	t.Helper()
	bcast, viewer := pid(1), pid(2)
	key := newKey(t)
	m := &tree.StreamManifest{StreamID: "s1", Broadcaster: bcast, Epoch: 2, Subscribers: []types.PeerID{viewer},
		ParentMap: map[types.PeerID]types.PeerID{viewer: bcast}, DistributionTree: map[types.PeerID][]types.PeerID{bcast: {viewer}}}
	be, ve := tree.NewStreamTreeEngine(), tree.NewStreamTreeEngine()
	be.ApplyManifest(m)
	ve.ApplyManifest(m)
	bs := &mockSender{}
	g := &gateViewer{c: &mockConsumer{}}
	b := NewMediaDispatcher(bcast, bs, nil, be)
	g.v = NewMediaDispatcher(viewer, &mockSender{}, g.c, ve)
	t.Cleanup(func() { b.Close(); g.v.Close() })
	require.NoError(t, b.SetRoomKey(key))
	require.NoError(t, g.v.SetRoomKey(key))
	g.v.SetStreamWatching("s1", true)
	g.v.OnVideoLoss = func(string, types.PeerID) { g.losses.Add(1) }
	if maxCap != capAll {
		b.SetChildLayers("s1", viewer, true, maxCap)
	}
	want := 0
	for _, p := range pkts {
		require.NoError(t, b.BroadcastLocalVideo("s1", p))
		if _, mk, _ := frameOf(t, p); mk.Key || mk.Class() <= maxCap {
			want++
		}
	}
	require.Eventually(t, func() bool {
		units, _, _ := opened(t, bs, viewer, key)
		return len(units) >= want
	}, 2*time.Second, 5*time.Millisecond)
	for _, f := range bs.to(viewer) {
		p, err := Decode(f.data)
		require.NoError(t, err)
		if p.Kind != FrameVideo {
			continue
		}
		plain, err := OpenUnit(p, p.Payload, key)
		require.NoError(t, err)
		fr, mk, _ := frameOf(t, plain)
		g.units = append(g.units, gateUnitRaw{raw: f.data, frame: fr, idx: int(mk.Index)})
	}
	require.Len(t, g.units, want)
	return g
}

// feed hands the viewer the units that keep lets through, a frame's worth of time apart.
func (g *gateViewer) feed(t *testing.T, keep func(u gateUnitRaw) bool) {
	t.Helper()
	for _, u := range g.units {
		if keep == nil || keep(u) {
			require.NoError(t, g.v.ProcessIncomingVideo(u.raw, pid(1)))
		}
	}
}

// got is what the webview was given: the packets of each frame, and the RTP numbers in order.
func (g *gateViewer) got(t *testing.T) (frames map[int]int, seqs []uint16) {
	t.Helper()
	g.c.mu.Lock()
	defer g.c.mu.Unlock()
	frames = map[int]int{}
	for _, p := range g.c.videoPackets {
		fr, _, seq := frameOf(t, p.Payload)
		frames[fr]++
		seqs = append(seqs, seq)
	}
	return frames, seqs
}

func oneAfterAnother(t *testing.T, seqs []uint16) {
	t.Helper()
	for i := 1; i < len(seqs); i++ {
		require.Equal(t, seqs[i-1]+1, seqs[i], "packet %d of %d: the webview gets numbers without holes", i, len(seqs))
	}
}

const pastLossWait = 600 * time.Millisecond

// A frame of the top layer that lost any of its packets is not given to the webview at all, the
// numbering goes on without a hole, and nobody is asked for a keyframe.
func TestWholeGate_AnIncompleteTopFrameIsLeftOutWhole(t *testing.T) {
	for name, lost := range map[string]func(gateUnitRaw) bool{
		"its head":  func(u gateUnitRaw) bool { return u.frame == 5 && u.idx == 0 },
		"its tail":  func(u gateUnitRaw) bool { return u.frame == 5 && u.idx == 1 },
		"all of it": func(u gateUnitRaw) bool { return u.frame == 5 },
	} {
		t.Run(name, func(t *testing.T) {
			g := viewerOfLayers(t, 12, capAll)
			g.feed(t, func(u gateUnitRaw) bool { return !lost(u) })
			time.Sleep(pastLossWait)
			frames, seqs := g.got(t)
			assert.Zero(t, frames[5], "no part of the frame")
			for f := 0; f < 12; f++ {
				if f != 5 {
					assert.NotZero(t, frames[f], "frame %d", f)
				}
			}
			oneAfterAnother(t, seqs)
			assert.Zero(t, g.losses.Load(), "a frame of an upper layer is not worth a keyframe")
			if name != "all of it" {
				assert.Equal(t, uint64(1), g.v.StreamStats()["s1"].CutTop)
			}
		})
	}
}

// A middle-layer frame left out takes with it the top frame that refers to it; the stream goes on
// from the next base frame.
func TestWholeGate_AnIncompleteMiddleFrameTakesTheFrameAboveIt(t *testing.T) {
	for name, lost := range map[string]func(gateUnitRaw) bool{
		"its head":  func(u gateUnitRaw) bool { return u.frame == 6 && u.idx == 0 },
		"its tail":  func(u gateUnitRaw) bool { return u.frame == 6 && u.idx == 1 },
		"all of it": func(u gateUnitRaw) bool { return u.frame == 6 },
	} {
		t.Run(name, func(t *testing.T) {
			g := viewerOfLayers(t, 12, capAll)
			g.feed(t, func(u gateUnitRaw) bool { return !lost(u) })
			time.Sleep(pastLossWait)
			frames, seqs := g.got(t)
			assert.Zero(t, frames[6], "no part of the frame")
			assert.Zero(t, frames[7], "nor of the frame that refers to it")
			for _, f := range []int{0, 1, 2, 3, 4, 5, 8, 9, 10, 11} {
				assert.NotZero(t, frames[f], "frame %d", f)
			}
			oneAfterAnother(t, seqs)
			assert.Zero(t, g.losses.Load())
		})
	}
}

// A repair that comes before the wait is over costs nothing: every frame, in order.
func TestWholeGate_ARepairedUpperFrameIsGivenWhole(t *testing.T) {
	g := viewerOfLayers(t, 12, capAll)
	var late []gateUnitRaw
	g.feed(t, func(u gateUnitRaw) bool {
		if u.frame == 5 && u.idx == 0 {
			late = append(late, u)
			return false
		}
		return true
	})
	frames, _ := g.got(t)
	assert.Zero(t, frames[5], "the tail alone is not given while the head is still awaited")
	for _, u := range late {
		require.NoError(t, g.v.ProcessIncomingVideo(u.raw, pid(1)))
	}
	time.Sleep(pastLossWait)
	frames, seqs := g.got(t)
	assert.Equal(t, 2, frames[5])
	assert.Len(t, seqs, len(g.units))
	oneAfterAnother(t, seqs)
	assert.Zero(t, g.losses.Load())
}

// An incomplete base frame is as before: what comes is given at once, the hole stays in the
// numbering and a keyframe is asked for.
func TestWholeGate_ALostBaseFrameIsAsBefore(t *testing.T) {
	g := viewerOfLayers(t, 12, capAll)
	g.feed(t, func(u gateUnitRaw) bool { return !(u.frame == 4 && u.idx == 1) })
	frames, seqs := g.got(t)
	assert.Equal(t, 2, frames[4])
	assert.Len(t, seqs, len(g.units)-1, "nothing waits behind a hole in the base")
	time.Sleep(pastLossWait)
	assert.Equal(t, int32(1), g.losses.Load())
}

// A base packet lost behind an upper frame that waits: the upper frame is still never given in
// part, what follows goes once its wait is over, and the base loss asks for a keyframe.
func TestWholeGate_ABaseLossBehindAWaitingFrame(t *testing.T) {
	g := viewerOfLayers(t, 12, capAll)
	g.feed(t, func(u gateUnitRaw) bool { return !(u.frame == 7 && u.idx == 1) && !(u.frame == 8 && u.idx == 0) })
	time.Sleep(pastLossWait)
	frames, seqs := g.got(t)
	assert.Zero(t, frames[7])
	assert.Equal(t, 2, frames[8])
	assert.NotZero(t, frames[11])
	assert.Len(t, seqs, len(g.units)-3)
	assert.Equal(t, int32(1), g.losses.Load())
}

// A viewer whose layers are cut gets the same: its own numbering stays without holes.
func TestWholeGate_ACappedViewerKeepsItsNumbering(t *testing.T) {
	g := viewerOfLayers(t, 16, capMid)
	g.feed(t, func(u gateUnitRaw) bool { return !(u.frame == 6 && u.idx == 1) })
	time.Sleep(pastLossWait)
	frames, seqs := g.got(t)
	assert.Zero(t, frames[6])
	for _, f := range []int{0, 2, 4, 8, 10, 12, 14} {
		assert.NotZero(t, frames[f], "frame %d", f)
	}
	oneAfterAnother(t, seqs)
	assert.Zero(t, g.losses.Load())
}

// A clean stream goes through as it came.
func TestWholeGate_ACleanStreamIsNotHeld(t *testing.T) {
	g := viewerOfLayers(t, 12, capAll)
	g.feed(t, nil)
	_, seqs := g.got(t)
	assert.Len(t, seqs, len(g.units), "at once, with no wait")
	oneAfterAnother(t, seqs)
}

// inPlace checks that what the webview was given, sorted, takes every number once and skips none
// but missing of them.
func inPlace(t *testing.T, seqs []uint16, missing int) {
	t.Helper()
	s := slices.Clone(seqs)
	slices.Sort(s)
	require.Len(t, slices.Compact(slices.Clone(s)), len(s), "no number is given twice")
	assert.Equal(t, len(s)+missing, int(s[len(s)-1]-s[0])+1, "numbers left empty")
}

func is(frame, idx int) func(gateUnitRaw) bool {
	return func(u gateUnitRaw) bool { return u.frame == frame && u.idx == idx }
}

// takeOut feeds the units from frame from to frame to, without those lost picks, and returns what
// was kept back.
func (g *gateViewer) takeOut(t *testing.T, from, to int, lost ...func(gateUnitRaw) bool) (kept []gateUnitRaw) {
	t.Helper()
	g.feed(t, func(u gateUnitRaw) bool {
		if u.frame < from || u.frame > to {
			return false
		}
		for _, l := range lost {
			if l(u) {
				kept = append(kept, u)
				return false
			}
		}
		return true
	})
	return kept
}

func (g *gateViewer) late(t *testing.T, units ...gateUnitRaw) {
	t.Helper()
	for _, u := range units {
		require.NoError(t, g.v.ProcessIncomingVideo(u.raw, pid(1)))
	}
}

// A base packet repaired after the upper frame before it was left out takes its own place.
func TestWholeGate_ALateBaseRepairAfterACutTakesItsPlace(t *testing.T) {
	g := viewerOfLayers(t, 12, capAll)
	kept := g.takeOut(t, 0, 11, is(7, 1), is(8, 0))
	require.Len(t, kept, 2)
	time.Sleep(pastLossWait)
	g.late(t, kept[1])
	frames, seqs := g.got(t)
	assert.Zero(t, frames[7])
	assert.Equal(t, 3, frames[8])
	inPlace(t, seqs, 0)
}

// The same while the next upper frame is waiting.
func TestWholeGate_ALateBaseRepairWhileAFrameWaits(t *testing.T) {
	g := viewerOfLayers(t, 16, capAll)
	kept := g.takeOut(t, 0, 10, is(7, 1), is(8, 0))
	time.Sleep(pastLossWait)
	g.takeOut(t, 11, 15, is(11, 1))
	g.late(t, kept[1])
	time.Sleep(pastLossWait)
	frames, seqs := g.got(t)
	assert.Zero(t, frames[11])
	assert.Equal(t, 3, frames[8])
	inPlace(t, seqs, 0)
}

// The head of an upper frame lost together with the end of the base frame before it: the frame is
// left out with its numbers, and the base repair that comes later leaves no hole.
func TestWholeGate_AFrameThatLostItsHeadWithTheBaseBeforeIt(t *testing.T) {
	g := viewerOfLayers(t, 12, capAll)
	kept := g.takeOut(t, 0, 11, is(4, 2), is(5, 0))
	time.Sleep(pastLossWait)
	g.late(t, kept...)
	frames, seqs := g.got(t)
	assert.Zero(t, frames[5])
	assert.Equal(t, 3, frames[4])
	inPlace(t, seqs, 0)
}
