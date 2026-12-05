package media

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// E30-FEC-1d. A NACK went 20 ms after a gap showed, often before the parity that repairs it had come. While a stream
// goes out with parity, a lost unit is asked for once its block's parity came short of repairing it, or after
// parityHold at the latest; a stream with no parity is as before.

func TestNackWaitOnAClock(t *testing.T) {
	var s paritySeen
	t0 := time.Unix(1000, 0)
	at := func(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }
	assert.False(t, s.active(t0))
	assert.True(t, s.mayAsk(5, t0, at(20)), "no parity: as before")

	s.note(10, 14, t0)
	assert.True(t, s.active(at(500)))
	assert.False(t, s.mayAsk(20, t0, at(20)), "its block is still open")
	assert.False(t, s.mayAsk(20, t0, at(99)))
	assert.True(t, s.mayAsk(20, t0, at(100)), "the parity may be lost")
	for _, seq := range []uint32{10, 12, 14} {
		assert.True(t, s.mayAsk(seq, t0, at(20)), "unit %d: its block's parity came", seq)
	}
	assert.False(t, s.mayAsk(15, t0, at(20)))
	assert.False(t, s.mayAsk(9, t0, at(20)))

	assert.False(t, s.active(at(1001)), "no parity for a second: the share went to none")
	assert.True(t, s.mayAsk(20, at(1001), at(1021)))

	for i := range uint32(3 * paritySpans) {
		s.note(100+i, 100+i, t0)
	}
	assert.True(t, s.mayAsk(100+3*paritySpans-1, t0, at(20)), "the newest blocks are remembered")
}

// nackLog is when a viewer asked for what.
type nackLog struct {
	mu    sync.Mutex
	asked map[uint32]time.Time
}

func watchNacks(v *MediaDispatcher) *nackLog {
	l := &nackLog{asked: map[uint32]time.Time{}}
	v.OnVideoNack = func(_ string, lost []NackEntry) {
		l.mu.Lock()
		defer l.mu.Unlock()
		for _, e := range lost {
			if _, ok := l.asked[e.Seq]; !ok {
				l.asked[e.Seq] = time.Now()
			}
		}
	}
	return l
}

func (l *nackLog) at(seq uint32) (time.Time, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	t, ok := l.asked[seq]
	return t, ok
}

// nackPath is a viewer that took the first frame of a stream with its parity, and the second and third frames, five
// units each, still to deliver.
func nackPath(t *testing.T) (v *MediaDispatcher, video, parity []wireFrag, l *nackLog) {
	b, v, bs, _, viewer := fecPair(t)
	sent := rsFrames(t, b, 3, 5, 600)
	video, parity = sentTo(t, bs, viewer, len(sent)+3)
	require.Len(t, parity, 3)
	return v, video, parity, watchNacks(v)
}

func give(t *testing.T, v *MediaDispatcher, f ...wireFrag) {
	for _, w := range f {
		require.NoError(t, v.ProcessIncomingVideo(w.data, pid(1)))
	}
}

func TestNackWaitsForTheBlockWhileThereIsParity(t *testing.T) {
	v, video, parity, l := nackPath(t)
	give(t, v, video[:5]...)
	give(t, v, parity[0])
	gap := time.Now()
	give(t, v, video[5], video[7]) // unit 7 is missing, its block's parity not here yet
	time.Sleep(70 * time.Millisecond)
	_, ok := l.at(7)
	require.False(t, ok, "asked before the block could close")
	require.Eventually(t, func() bool { _, ok := l.at(7); return ok }, time.Second, 5*time.Millisecond, "the parity was lost")
	when, _ := l.at(7)
	assert.GreaterOrEqual(t, when.Sub(gap), parityHold)
	assert.Less(t, when.Sub(gap), parityHold+50*time.Millisecond, "it does not wait for a retry")
}

func TestNackNoneForWhatTheParityRepairs(t *testing.T) {
	v, video, parity, l := nackPath(t)
	give(t, v, video[:5]...)
	give(t, v, parity[0])
	give(t, v, video[5], video[7], video[8], video[9])
	time.Sleep(40 * time.Millisecond)
	give(t, v, parity[1])
	time.Sleep(parityHold + 60*time.Millisecond)
	_, ok := l.at(7)
	assert.False(t, ok)
}

func TestNackAtOnceWhenTheParityIsShort(t *testing.T) {
	v, video, parity, l := nackPath(t)
	give(t, v, video[:5]...)
	give(t, v, parity[0])
	start := time.Now()
	give(t, v, video[5], video[8], video[9], parity[1]) // two lost, one parity
	require.Eventually(t, func() bool { _, ok := l.at(7); return ok }, time.Second, time.Millisecond)
	when, _ := l.at(7)
	assert.Less(t, when.Sub(start), parityHold-10*time.Millisecond)
	assert.GreaterOrEqual(t, when.Sub(start), nackDelay)
}

// The last unit of a frame is lost: its parity is here before the next frame shows the gap.
func TestNackAtOnceWhenTheShortParityCameFirst(t *testing.T) {
	v, video, parity, l := nackPath(t)
	give(t, v, video[:5]...)
	give(t, v, parity[0])
	give(t, v, video[5], video[6], video[7], parity[1]) // units 9 and 10 lost
	start := time.Now()
	give(t, v, video[10])
	require.Eventually(t, func() bool { _, ok := l.at(9); return ok }, time.Second, time.Millisecond)
	when, _ := l.at(9)
	assert.Less(t, when.Sub(start), parityHold-10*time.Millisecond)
}

func TestNackWithoutParityIsAsBefore(t *testing.T) {
	v, video, _, l := nackPath(t)
	give(t, v, video[:5]...)
	start := time.Now()
	give(t, v, video[5], video[7])
	require.Eventually(t, func() bool { _, ok := l.at(7); return ok }, time.Second, time.Millisecond)
	when, _ := l.at(7)
	assert.Less(t, when.Sub(start), parityHold-10*time.Millisecond)
}

// A NACK that goes later is given as much longer before the unit counts as lost.
func TestNackWaitIsAddedToTheLossWait(t *testing.T) {
	v, video, parity, _ := nackPath(t)
	v.mu.Lock()
	wait, _ := v.lossTimingLocked("s1")
	v.mu.Unlock()
	assert.Equal(t, reorderWindow, wait)
	give(t, v, video[:5]...)
	give(t, v, parity[0])
	v.mu.Lock()
	wait, _ = v.lossTimingLocked("s1")
	v.mu.Unlock()
	assert.Equal(t, reorderWindow+parityHold-nackDelay, wait)
}

// A unit lost with its parity is asked for late; the gate gives that NACK as much longer before it asks the
// broadcaster for a recovery frame, which a resend a round trip later makes needless.
func TestRefGate_ANackThatWaitsForParityIsGivenItsTime(t *testing.T) {
	for _, rtt := range []time.Duration{5 * time.Millisecond, 40 * time.Millisecond, 100 * time.Millisecond} {
		t.Run(rtt.String(), func(t *testing.T) {
			g, a := refViewer(t, layeredFrames(t, 10))
			lost := map[uint32][]byte{}
			for _, u := range g.units {
				if u.frame == 4 {
					p, err := Decode(u.raw)
					require.NoError(t, err)
					lost[p.Seq] = u.raw
				}
			}
			var once sync.Once
			g.v.OnVideoNack = func(string, []NackEntry) {
				once.Do(func() {
					time.AfterFunc(rtt, func() {
						for _, raw := range lost {
							assert.NoError(t, g.v.ProcessIncomingVideo(raw, pid(1)))
						}
					})
				})
			}
			g.v.mu.Lock()
			g.v.sampleRTTLocked("s1", rtt)
			s := &paritySeen{}
			s.note(1<<31, 1<<31, time.Now()) // the stream goes with parity, none of it of the lost unit's block
			g.v.parity = map[string]*paritySeen{"s1": s}
			g.v.mu.Unlock()
			g.feed(t, frameLost(4))
			time.Sleep(pastLossWait)
			assert.Zero(t, a.count(), "no recovery asked for what the NACK repairs")
			assert.Zero(t, g.losses.Load())
			frames, _ := g.got(t)
			assert.NotZero(t, frames[9], "repaired and given")
		})
	}
}

// With a resend that never comes, the keyframe is not asked for before the recovery asked after the late NACK had its
// time: refNackTime, the wait for parity, a round trip and refSpare.
func TestRefGate_WithParityTheKeyframeWaitsForTheLateAsk(t *testing.T) {
	const rtt = 100 * time.Millisecond
	g, a := refViewer(t, layeredFrames(t, 7))
	g.v.mu.Lock()
	g.v.sampleRTTLocked("s1", rtt)
	s := &paritySeen{}
	s.note(1<<31, 1<<31, time.Now())
	g.v.parity = map[string]*paritySeen{"s1": s}
	g.v.mu.Unlock()
	start := time.Now()
	g.feed(t, frameLost(4))
	require.Eventually(t, func() bool { return g.v.StreamStats()["s1"].RefFallback == 1 }, time.Second, 2*time.Millisecond)
	assert.GreaterOrEqual(t, time.Since(start), refNackTime(rtt)+parityHold-nackDelay+rtt+refSpare-5*time.Millisecond)
	assert.NotZero(t, a.count(), "a recovery was asked for first")
}

func parityKept(v *MediaDispatcher) bool {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.parity["s1"] != nil
}

func TestNackParityRecordGoesWhenTheParityStops(t *testing.T) {
	v, _, parity, _ := nackPath(t)
	give(t, v, parity[0])
	require.True(t, parityKept(v))
	require.Eventually(t, func() bool { return !parityKept(v) }, parityRecent+3*time.Second, 50*time.Millisecond)
}

func TestNackParityRecordGoesWithAForgottenStream(t *testing.T) {
	v, _, parity, _ := nackPath(t)
	give(t, v, parity[0])
	require.True(t, parityKept(v))
	v.ForgetStream("s1")
	assert.False(t, parityKept(v))
}
