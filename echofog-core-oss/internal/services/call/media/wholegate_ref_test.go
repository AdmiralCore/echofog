package media

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/pkg/videolayer"
)

// layeredFrames gives frame f the RTP timestamp f*1500.
func tsOf(frame int) uint32 { return uint32(frame) * 1500 }

// remade changes the packets of one frame.
func remade(t *testing.T, pkts [][]byte, frame int, change func(p *rtp.Packet, m *videolayer.Mark)) [][]byte {
	t.Helper()
	out := slices.Clone(pkts)
	for i, b := range out {
		fr, m, _ := frameOf(t, b)
		if fr != frame {
			continue
		}
		var p rtp.Packet
		require.NoError(t, p.Unmarshal(b))
		change(&p, &m)
		require.NoError(t, p.Header.SetExtension(videolayer.ExtensionID, m.Data()))
		nb, err := p.Marshal()
		require.NoError(t, err)
		out[i] = nb
	}
	return out
}

// recoveryAt marks a frame as a recovery frame that refers to nothing newer than frame base.
func recoveryAt(t *testing.T, pkts [][]byte, frame, base int) [][]byte {
	return remade(t, pkts, frame, func(p *rtp.Packet, _ *videolayer.Mark) {
		require.NoError(t, p.Header.SetExtension(videolayer.RecoveryID, videolayer.RecoveryData(tsOf(base))))
	})
}

type askLog struct {
	mu    sync.Mutex
	at    []time.Time
	after []uint32
	seen  []uint32
}

func (a *askLog) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.at)
}

// refViewer is a viewer of a stream whose broadcaster answers ref_invalidate.
func refViewer(t *testing.T, pkts [][]byte) (*gateViewer, *askLog) {
	t.Helper()
	g := viewerOf(t, pkts, capAll)
	a := &askLog{}
	g.v.OnRefInvalidate = func(_ string, after, seen uint32) {
		a.mu.Lock()
		a.at, a.after, a.seen = append(a.at, time.Now()), append(a.after, after), append(a.seen, seen)
		a.mu.Unlock()
	}
	g.v.SetRefRecovery("s1", true)
	return g, a
}

func frameLost(f int) func(gateUnitRaw) bool {
	return func(u gateUnitRaw) bool { return u.frame != f }
}

// A recovery frame that refers only to what the viewer has ends the wait: what was held behind the
// loss is dropped, the numbers close up, and no keyframe is asked for.
func TestRefGate_ARecoveryFrameIsTakenAndTheHeldDropped(t *testing.T) {
	g, _ := refViewer(t, recoveryAt(t, layeredFrames(t, 16), 8, 3))
	g.feed(t, frameLost(4))
	frames, seqs := g.got(t)
	for f := 0; f < 16; f++ {
		if f >= 4 && f < 8 {
			assert.Zero(t, frames[f], "frame %d refers to what was lost", f)
		} else {
			assert.NotZero(t, frames[f], "frame %d is given at once", f)
		}
	}
	oneAfterAnother(t, seqs)
	time.Sleep(pastLossWait)
	assert.Zero(t, g.losses.Load(), "no keyframe")
	assert.Equal(t, uint64(1), g.v.StreamStats()["s1"].RefRecovered)
}

// A recovery frame that may refer to a frame the viewer lacks is not for it.
func TestRefGate_ARecoveryFrameFromALaterBaseIsNotTaken(t *testing.T) {
	g, _ := refViewer(t, recoveryAt(t, layeredFrames(t, 16), 8, 4))
	g.feed(t, frameLost(4))
	frames, _ := g.got(t)
	assert.Zero(t, frames[8], "its base is the frame that was lost")
	time.Sleep(pastLossWait)
	assert.Equal(t, int32(1), g.losses.Load(), "then a keyframe, as before")
}

// While nothing comes, a recovery is asked for at most three times, 100 ms apart, naming the last
// frame had whole and the newest seen; then the keyframe request of old, and the stream is given on
// with its hole.
func TestRefGate_AsksThenFallsBackToAKeyframe(t *testing.T) {
	g, a := refViewer(t, layeredFrames(t, 16))
	start := time.Now()
	g.feed(t, frameLost(4))
	time.Sleep(200 * time.Millisecond)
	assert.Zero(t, g.losses.Load(), "no keyframe while a recovery may come")
	frames, _ := g.got(t)
	assert.Zero(t, frames[8], "held behind the loss")
	time.Sleep(pastLossWait)
	a.mu.Lock()
	defer a.mu.Unlock()
	require.NotEmpty(t, a.at)
	assert.LessOrEqual(t, len(a.at), 3, "at most three a loss")
	assert.GreaterOrEqual(t, a.at[0].Sub(start), 80*time.Millisecond, "a NACK gets its chance first")
	assert.Less(t, a.at[0].Sub(start), 140*time.Millisecond, "with no parity, no longer than the NACK needs")
	for i := 1; i < len(a.at); i++ {
		assert.GreaterOrEqual(t, a.at[i].Sub(a.at[i-1]), 95*time.Millisecond, "ask %d", i)
	}
	assert.Equal(t, tsOf(3), a.after[0], "the newest frame had whole")
	assert.Equal(t, tsOf(15), a.seen[0], "the newest frame seen")
	assert.Equal(t, int32(1), g.losses.Load())
	assert.Equal(t, uint64(1), g.v.StreamStats()["s1"].RefFallback)
	frames, _ = g.got(t)
	assert.NotZero(t, frames[15], "given on after the wait, as before")
}

// A base frame repaired in time is given in its place; part of a frame is never given.
func TestRefGate_ARepairedBaseFrameIsGivenInOrder(t *testing.T) {
	g, a := refViewer(t, layeredFrames(t, 12))
	lost := g.takeOut(t, 0, len(g.units), is(4, 1))
	time.Sleep(40 * time.Millisecond)
	frames, _ := g.got(t)
	assert.Zero(t, frames[4], "no part of a base frame")
	g.late(t, lost...)
	time.Sleep(pastLossWait)
	frames, seqs := g.got(t)
	for f := 0; f < 12; f++ {
		assert.NotZero(t, frames[f], "frame %d", f)
	}
	oneAfterAnother(t, seqs)
	assert.Zero(t, a.count())
	assert.Zero(t, g.losses.Load())
}

// A part of a base frame that was lost is covered by the recovery frame: none of it is given.
func TestRefGate_APartialBaseFrameIsNeverGiven(t *testing.T) {
	g, _ := refViewer(t, recoveryAt(t, layeredFrames(t, 12), 8, 3))
	g.feed(t, func(u gateUnitRaw) bool { return !(u.frame == 4 && u.idx == 2) })
	frames, seqs := g.got(t)
	assert.Zero(t, frames[4])
	assert.NotZero(t, frames[8])
	oneAfterAnother(t, seqs)
}

// A keyframe ends the wait as a recovery frame does.
func TestRefGate_AKeyframeEndsTheWait(t *testing.T) {
	pkts := remade(t, layeredFrames(t, 12), 8, func(_ *rtp.Packet, m *videolayer.Mark) { m.Key = true })
	g, _ := refViewer(t, pkts)
	g.feed(t, frameLost(4))
	frames, seqs := g.got(t)
	assert.NotZero(t, frames[8])
	assert.Zero(t, frames[5])
	oneAfterAnother(t, seqs)
}

// Upper layers are left out as before: nothing is asked for. A clean stream is not held.
func TestRefGate_UpperLossAndCleanStreamAskNothing(t *testing.T) {
	g, a := refViewer(t, layeredFrames(t, 12))
	g.feed(t, frameLost(5))
	time.Sleep(pastLossWait)
	frames, seqs := g.got(t)
	assert.NotZero(t, frames[11])
	oneAfterAnother(t, seqs)
	assert.Zero(t, a.count())
	assert.Zero(t, g.losses.Load())

	clean, ca := refViewer(t, layeredFrames(t, 12))
	clean.feed(t, nil)
	_, seqs = clean.got(t)
	assert.Len(t, seqs, len(clean.units), "a clean stream goes as it comes")
	assert.Zero(t, ca.count())
}

// Past the marks of shifted numbers it keeps, the gate cannot tell where a very late unit belongs:
// it is not given, rather than under a number another packet has.
func TestWholeGate_AVeryLateRepairNeverTakesANumberTwice(t *testing.T) {
	g := viewerOfLayers(t, 80, capAll)
	var lost []func(gateUnitRaw) bool
	lost = append(lost, is(4, 0))
	for f := 5; f < 5+2*19; f += 2 {
		lost = append(lost, is(f, 0))
	}
	out := g.takeOut(t, 0, len(g.units), lost...)
	time.Sleep(pastLossWait)
	require.Greater(t, g.v.StreamStats()["s1"].CutTop, uint64(16), "more frames left out than marks kept")
	g.late(t, out[0])
	time.Sleep(50 * time.Millisecond)
	_, seqs := g.got(t)
	if last := seqs[len(seqs)-1]; last != 1009 {
		// not given at all: the newest number given stays where the stream was
		assert.Greater(t, last, uint16(1100), "given under %d, not the number that was left for it", last)
	}
}

// A hole inside a base frame that no recovery ends is passed as before: every packet that came is
// given once.
func TestRefGate_AHoleInsideABaseFrameIsPassedOnce(t *testing.T) {
	g, _ := refViewer(t, layeredFrames(t, 12))
	g.feed(t, func(u gateUnitRaw) bool { return !(u.frame == 4 && u.idx == 1) })
	time.Sleep(pastLossWait)
	frames, seqs := g.got(t)
	assert.Equal(t, 2, frames[4], "its head and its tail")
	assert.NotZero(t, frames[11])
	assert.Len(t, seqs, len(g.units)-1)
	seen := map[uint16]bool{}
	for _, s := range seqs {
		require.False(t, seen[s], "number %d given twice", s)
		seen[s] = true
	}
	assert.Equal(t, int32(1), g.losses.Load())
}

func framesIn(from, to int, lost int) func(gateUnitRaw) bool {
	return func(u gateUnitRaw) bool { return u.frame >= from && u.frame <= to && u.frame != lost }
}

// Once a hole in the base was given up on, what follows refers to what was lost: no frame is had
// whole with what it refers to, nothing is asked for, and no recovery frame is taken until a
// keyframe has been given.
func TestRefGate_AfterAGiveUpNothingIsWholeUntilAKeyframe(t *testing.T) {
	g, a := refViewer(t, recoveryAt(t, layeredFrames(t, 24), 20, 15))
	g.feed(t, framesIn(0, 15, 4))
	time.Sleep(pastLossWait)
	require.Equal(t, int32(1), g.losses.Load())
	asked := a.count()
	g.feed(t, framesIn(16, 23, 16))
	frames, _ := g.got(t)
	assert.Zero(t, frames[20], "its base refers to the frame lost before")
	time.Sleep(pastLossWait)
	assert.Equal(t, asked, a.count(), "nothing to name, nothing asked")
	assert.Zero(t, g.v.StreamStats()["s1"].RefRecovered)
	assert.Equal(t, int32(2), g.losses.Load())
}

// A whole keyframe makes the chain whole again.
func TestRefGate_AKeyframeAfterAGiveUpRestoresRecovery(t *testing.T) {
	pkts := remade(t, layeredFrames(t, 20), 8, func(_ *rtp.Packet, m *videolayer.Mark) { m.Key = true })
	g, _ := refViewer(t, recoveryAt(t, pkts, 16, 11))
	g.feed(t, framesIn(0, 7, 4))
	time.Sleep(pastLossWait)
	g.feed(t, framesIn(8, 19, 12))
	frames, _ := g.got(t)
	assert.Zero(t, frames[13])
	assert.NotZero(t, frames[16])
	assert.Equal(t, uint64(1), g.v.StreamStats()["s1"].RefRecovered)
}

// A viewer that came in between keyframes has nothing whole to name until one comes.
func TestRefGate_AStreamJoinedBetweenKeyframesNamesNothing(t *testing.T) {
	g, a := refViewer(t, recoveryAt(t, layeredFrames(t, 20), 16, 11))
	g.feed(t, framesIn(4, 19, 12))
	frames, _ := g.got(t)
	assert.Zero(t, frames[16])
	time.Sleep(pastLossWait)
	assert.Zero(t, a.count())
	assert.Equal(t, int32(1), g.losses.Load())
}

// The packets of the stream's opening keyframe may come in any order: it counts all the same, and
// the first loss after it can be recovered from.
func TestRefGate_AnOpeningKeyframeOutOfOrderCounts(t *testing.T) {
	g, a := refViewer(t, recoveryAt(t, layeredFrames(t, 16), 8, 3))
	require.Equal(t, 0, g.units[0].frame)
	require.Equal(t, 0, g.units[1].frame)
	g.units[0], g.units[1] = g.units[1], g.units[0]
	g.feed(t, frameLost(4))
	time.Sleep(pastLossWait)
	frames, seqs := g.got(t)
	units := 0
	for _, u := range g.units {
		if u.frame == 0 {
			units++
		}
	}
	assert.Equal(t, units, frames[0], "the whole opening keyframe")
	assert.Equal(t, uint64(1), g.v.StreamStats()["s1"].RefRecovered)
	assert.NotZero(t, frames[8])
	oneAfterAnother(t, seqs)
	assert.Zero(t, g.losses.Load())
	assert.Zero(t, a.count(), "the recovery frame came with the rest")
}

// The NACK is given a round trip and a half from its going out, 60 ms at least, before a recovery
// is asked for.
func TestRefGate_ARecoveryIsAskedOnlyAfterTheNackHadItsTime(t *testing.T) {
	g, a := refViewer(t, layeredFrames(t, 10))
	g.v.mu.Lock()
	g.v.sampleRTTLocked("s1", 100*time.Millisecond)
	g.v.mu.Unlock()
	start := time.Now()
	g.feed(t, frameLost(4))
	require.Eventually(t, func() bool { return a.count() > 0 }, time.Second, 2*time.Millisecond)
	a.mu.Lock()
	defer a.mu.Unlock()
	assert.GreaterOrEqual(t, a.at[0].Sub(start), 168*time.Millisecond)
}

// An ask the encoder could only refuse, with more frames newer than its window by the time it got
// there, is not sent: the keyframe is asked for at once, and once.
func TestRefGate_AnAskPastTheWindowIsAKeyframeAtOnce(t *testing.T) {
	g, a := refViewer(t, layeredFrames(t, 40))
	g.feed(t, frameLost(4))
	require.Eventually(t, func() bool { return g.losses.Load() == 1 }, 200*time.Millisecond, 2*time.Millisecond)
	time.Sleep(pastLossWait)
	assert.Zero(t, a.count())
	assert.Equal(t, int32(1), g.losses.Load(), "not another at the end of the wait")
}

// A repeat that has meanwhile fallen past the window is not sent either.
func TestRefGate_ARepeatPastTheWindowIsAKeyframe(t *testing.T) {
	g, a := refViewer(t, layeredFrames(t, 40))
	g.feed(t, func(u gateUnitRaw) bool { return u.frame != 4 && u.frame < 12 })
	require.Eventually(t, func() bool { return a.count() == 1 }, time.Second, 2*time.Millisecond)
	g.feed(t, func(u gateUnitRaw) bool { return u.frame >= 12 })
	time.Sleep(pastLossWait)
	assert.Equal(t, 1, a.count())
	assert.Equal(t, int32(1), g.losses.Load())
}

// A stream whose encoder holds a smaller buffer is told of a smaller window.
func TestRefGate_TheWindowOfTheStreamCounts(t *testing.T) {
	g, a := refViewer(t, layeredFrames(t, 16))
	g.v.SetRefWindow("s1", 8)
	g.feed(t, frameLost(4))
	require.Eventually(t, func() bool { return g.losses.Load() == 1 }, 200*time.Millisecond, 2*time.Millisecond)
	assert.Zero(t, a.count())
}

// A viewer behind a relay does not see the second hop: it keeps a margin of a round trip and a half
// and a frame, and past it neither asks nor hurries the keyframe — the loss goes the way it went
// before there was a recovery.
func TestRefGate_BehindARelayAMarginIsKept(t *testing.T) {
	for _, frames := range []int{18, 40} {
		g, a := refViewer(t, layeredFrames(t, frames))
		g.v.SetRefBehindRelay("s1", true)
		g.feed(t, frameLost(4))
		time.Sleep(200 * time.Millisecond)
		assert.Zero(t, a.count(), "%d frames", frames)
		assert.Zero(t, g.losses.Load(), "%d frames: no keyframe before the NACKs had their time", frames)
		time.Sleep(pastLossWait)
		assert.Zero(t, a.count(), "%d frames", frames)
		assert.Equal(t, int32(1), g.losses.Load(), "%d frames", frames)
	}
}

func TestRefGate_BehindARelayAnAskWithinTheMarginIsMade(t *testing.T) {
	g, a := refViewer(t, layeredFrames(t, 16))
	g.v.SetRefBehindRelay("s1", true)
	g.feed(t, frameLost(4))
	require.Eventually(t, func() bool { return a.count() > 0 }, 250*time.Millisecond, 2*time.Millisecond)
}

// keyAt marks a frame as a keyframe.
func keyAt(t *testing.T, pkts [][]byte, frame int) [][]byte {
	return remade(t, pkts, frame, func(_ *rtp.Packet, m *videolayer.Mark) { m.Key = true })
}

func framesBetween(from, to, lost int) func(gateUnitRaw) bool {
	return func(u gateUnitRaw) bool { return u.frame >= from && u.frame < to && u.frame != lost }
}

// Two waits in a row that were asked for and ended in a keyframe stop the asks for a while.
func TestRefGate_TwoRefusalsInARowPauseTheAsks(t *testing.T) {
	g, a := refViewer(t, keyAt(t, keyAt(t, layeredFrames(t, 24), 8), 16))
	g.feed(t, framesBetween(0, 8, 4))
	require.Eventually(t, func() bool { return a.count() == 1 }, time.Second, 2*time.Millisecond)
	g.feed(t, framesBetween(8, 16, 12))
	require.Eventually(t, func() bool { return a.count() == 2 }, time.Second, 2*time.Millisecond)
	g.feed(t, framesBetween(16, 24, 20))
	time.Sleep(pastLossWait)
	assert.Equal(t, 2, a.count(), "paused")
	assert.Equal(t, int32(1), g.losses.Load(), "the third loss went the old way")
}

// A recovery frame between them starts the count again.
func TestRefGate_ARecoveryBetweenRefusalsKeepsTheAsks(t *testing.T) {
	pkts := keyAt(t, keyAt(t, layeredFrames(t, 32), 8), 24)
	g, a := refViewer(t, recoveryAt(t, pkts, 16, 11))
	for i, from := range []int{0, 8, 16, 24} {
		g.feed(t, framesBetween(from, from+8, from+4))
		require.Eventually(t, func() bool { return a.count() == i+1 }, time.Second, 2*time.Millisecond, "loss %d", i)
	}
}

// On a long path the wait goes on well past the keyframe asked for in place of an ask past the
// window: its end does not ask for a second one.
func TestRefGate_OnALongPathTheEarlyKeyframeIsTheOnlyOne(t *testing.T) {
	g, a := refViewer(t, layeredFrames(t, 40))
	g.v.mu.Lock()
	g.v.sampleRTTLocked("s1", 300*time.Millisecond)
	g.v.mu.Unlock()
	g.feed(t, frameLost(4))
	require.Eventually(t, func() bool { return g.losses.Load() == 1 }, time.Second, 5*time.Millisecond)
	time.Sleep(900 * time.Millisecond)
	assert.Zero(t, a.count())
	assert.Equal(t, int32(1), g.losses.Load())
}

// The pause after two refusals is two seconds long: a loss after it is asked about again.
func TestRefGate_ThePauseOfTheAsksEnds(t *testing.T) {
	g, a := refViewer(t, keyAt(t, keyAt(t, keyAt(t, layeredFrames(t, 32), 8), 16), 24))
	g.feed(t, framesBetween(0, 8, 4))
	require.Eventually(t, func() bool { return a.count() == 1 }, time.Second, 2*time.Millisecond)
	g.feed(t, framesBetween(8, 16, 12))
	require.Eventually(t, func() bool { return a.count() == 2 }, time.Second, 2*time.Millisecond)
	g.feed(t, framesBetween(16, 24, 20))
	time.Sleep(pastLossWait)
	require.Equal(t, 2, a.count(), "paused")
	time.Sleep(2 * time.Second)
	g.feed(t, framesBetween(24, 32, 28))
	require.Eventually(t, func() bool { return a.count() == 3 }, time.Second, 2*time.Millisecond)
}

// The margin behind a relay counts a round trip and a half of our own hop: here 7500 ticks seen,
// 13500 for the 100 ms and 1500 for a frame pass a window of 14 frames, which a single round trip
// would not.
func TestRefGate_TheMarginCountsARoundTripAndAHalf(t *testing.T) {
	g := &wholeGate{}
	g.ref.step = 1500
	assert.True(t, g.pastMargin(tsOf(5), 100*time.Millisecond, 14))
	assert.False(t, g.pastMargin(tsOf(3), 100*time.Millisecond, 14), "no more than a round trip and a half")
}
