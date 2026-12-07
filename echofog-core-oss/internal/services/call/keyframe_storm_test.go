//go:build !android && !ios

package call

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stormRig is a broadcaster with two viewers on a fake clock; run asks for key pictures from them in turn.
type stormRig struct {
	t      *testing.T
	b      *cm
	from   []types.PeerID
	clk    *rwClock
	enc    *rwEncoder
	served []time.Time // when the encoder was asked
	asks   []time.Time // when the viewers asked
	asked  int
}

type cm = CallManager

// serveGathered lets the window of the gathered requests pass: what the limits allow is served.
func serveGathered(b *CallManager) {
	b.mu.Lock()
	for id, a := range b.activeRoom.keyframeOwed {
		b.activeRoom.keyframeOwed[id] = keyframeAsk{a.first.Add(-keyframeGatherMax), a.last.Add(-keyframeGather)}
	}
	b.serveGatheredKeyframesLocked(b.activeRoom, b.now())
	b.unlockAndFlush()
}

func newStormRig(t *testing.T) *stormRig {
	t.Helper()
	m := newMesh()
	nodes, _ := newRoom(t, m, 3)
	b, w1, w2 := nodes[1], nodes[0], nodes[2]
	clk := &rwClock{t: time.Now()}
	b.cm.now = clk.now
	enc := &rwEncoder{clk: clk.now}
	b.cm.SetLocalEncoder("screen", enc)
	q, _ := tree.QualityByID("1080p60")
	require.NoError(t, b.cm.StartStream("s", "screen", q))
	b.cm.SetRewindEnabled("s", false) // no periodic key pictures: only requests count here
	require.NoError(t, w1.cm.WatchStream("s"))
	require.NoError(t, w2.cm.WatchStream("s"))
	require.Eventually(t, func() bool {
		sm, ok := b.cm.StreamTree("s")
		return ok && len(sm.ParentMap) == 2
	}, 5*time.Second, 20*time.Millisecond)
	time.Sleep(300 * time.Millisecond) // the requests of the subscribes themselves have come
	r := &stormRig{t: t, b: b.cm, from: []types.PeerID{w1.id, w2.id}, clk: clk, enc: enc}
	r.run(90*time.Second, 0) // and are served and long past
	r.served, r.asks = nil, nil
	return r
}

// run lets d pass in steps of 20 ms, asking for a key picture every `every` (0: nobody asks).
func (r *stormRig) run(d, every time.Duration) {
	const step = 20 * time.Millisecond
	for at := time.Duration(0); at < d; at += step {
		before := r.enc.count()
		r.b.mu.Lock()
		if every > 0 && at%every == 0 {
			r.b.handleKeyframeRequestLocked(r.b.activeRoom, r.from[r.asked%len(r.from)], "s", r.clk.now())
			r.asked++
			r.asks = append(r.asks, r.clk.now())
		}
		r.b.keyframeTickLocked(r.b.activeRoom, r.clk.now())
		r.b.unlockAndFlush()
		if r.enc.count() > before {
			r.served = append(r.served, r.clk.now())
		}
		r.clk.advance(step)
	}
}

func TestKeyframeStorm_FiftyRequestsInASecondAreOneKeyPicture(t *testing.T) {
	r := newStormRig(t)
	start := r.clk.now()
	r.run(time.Second, 20*time.Millisecond) // fifty
	r.run(5*time.Second, 0)
	require.Len(t, r.served, 1, "one key picture for all of them")
	assert.LessOrEqual(t, r.served[0].Sub(start), 2*time.Second, "a newcomer waits at most two seconds")
}

func TestKeyframeStorm_ALoneRequestIsServedSoon(t *testing.T) {
	r := newStormRig(t)
	start := r.clk.now()
	r.run(20*time.Millisecond, 20*time.Millisecond)
	r.run(3*time.Second, 0)
	require.Len(t, r.served, 1)
	assert.LessOrEqual(t, r.served[0].Sub(start), 500*time.Millisecond)
}

// maxWait is the longest a request waited for a key picture; every one must have got one.
func (r *stormRig) maxWait() (longest time.Duration) {
	r.t.Helper()
	next := 0
	for _, at := range r.asks {
		for next < len(r.served) && r.served[next].Before(at) {
			next++
		}
		require.Less(r.t, next, len(r.served), "a request was never answered")
		longest = max(longest, r.served[next].Sub(at))
	}
	return longest
}

// the tick is 100 ms in a room and 20 ms here: the two seconds are kept to one step
const stormWait = 2*time.Second + 100*time.Millisecond

// Losses asked about every half second: no key picture sooner than two seconds after the last, and
// nobody waits longer than that.
func TestKeyframeStorm_SteadyLossesAreAnsweredWithinTwoSeconds(t *testing.T) {
	r := newStormRig(t)
	r.run(time.Minute, 500*time.Millisecond)
	r.run(5*time.Second, 0)
	assert.LessOrEqual(t, r.maxWait(), stormWait)
	for i := 1; i < len(r.served); i++ {
		assert.GreaterOrEqual(t, r.served[i].Sub(r.served[i-1]), 2*time.Second)
	}
}

// The periodic key pictures of the rewind buffers do not make a viewer wait.
func TestKeyframeStorm_WithRewindARequestStillWaitsTwoSecondsAtMost(t *testing.T) {
	r := newStormRig(t)
	r.b.SetRewindEnabled("s", true)
	r.run(30*time.Second, 0)
	r.served, r.asks = nil, nil
	r.run(2*time.Minute, 4*time.Second)
	r.run(5*time.Second, 0)
	assert.LessOrEqual(t, r.maxWait(), stormWait)
}
