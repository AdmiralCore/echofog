//go:build !android && !ios

package bridge

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/pion/rtp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// catchUpStand is a bridge connected to a browser's side, with a clock the test moves.
type catchUpStand struct {
	t       *testing.T
	b       *LocalMediaBridge
	ui      *fakeUI
	offer   string
	skew    atomic.Int64
	seq     uint16
	checked int
}

func newCatchUpStand(t *testing.T) *catchUpStand {
	t.Helper()
	s := &catchUpStand{t: t}
	b, err := NewLocalMediaBridge(Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = b.Close() })
	b.now = func() time.Time { return time.Now().Add(time.Duration(s.skew.Load())) }
	s.b = b
	s.offer, err = b.CreateOffer()
	require.NoError(t, err)
	ui, answer := newFakeUI(t, s.offer)
	t.Cleanup(func() { _ = ui.pc.Close() })
	require.NoError(t, b.SetRemoteAnswer(answer))
	s.ui = ui
	return s
}

func (s *catchUpStand) later(d time.Duration) { s.skew.Add(int64(d)) }

// next pushes video units of one stream until the browser's side gets one more, and returns the playout delay it
// carried (in ms), if any.
func (s *catchUpStand) next() (lo, hi int, carried bool) {
	s.t.Helper()
	const stream = "efslot-v0"
	// let what was pushed before arrive, so the packet taken below was written now
	time.Sleep(50 * time.Millisecond)
	s.checked = len(s.ui.packets(stream))
	var got []*rtp.Packet
	require.Eventually(s.t, func() bool {
		s.seq++
		require.NoError(s.t, s.b.PushRemoteVideo(&media.MediaPacket{StreamID: "screen_1", Broadcaster: peer(1), Payload: rtpUnit(s.t, 7, s.seq, uint32(s.seq)*1500, "v")}))
		got = s.ui.packets(stream)
		return len(got) > s.checked
	}, 10*time.Second, 5*time.Millisecond, "no video reached the browser's side")
	s.ui.mu.Lock()
	rcv := s.ui.receivers[stream]
	s.ui.mu.Unlock()
	for _, e := range rcv.GetParameters().HeaderExtensions {
		if e.URI != playoutDelayURI {
			continue
		}
		raw := got[len(got)-1].GetExtension(uint8(e.ID))
		if raw == nil {
			return 0, 0, false
		}
		var pd rtp.PlayoutDelayExtension
		require.NoError(s.t, pd.Unmarshal(raw))
		return int(pd.MinDelay) * 10, int(pd.MaxDelay) * 10, true
	}
	return 0, 0, false
}

func TestCatchUp_OffByDefaultTheLinkKnowsNothingOfIt(t *testing.T) {
	t.Setenv(catchUpSwitch, "")
	s := newCatchUpStand(t)
	assert.NotContains(t, s.offer, playoutDelayURI)
	_, _, carried := s.next()
	assert.False(t, carried)
	assert.False(t, s.b.CatchUp("v0"))
	_, _, carried = s.next()
	assert.False(t, carried)
}

func TestCatchUp_APulseIsShortAndTakenBack(t *testing.T) {
	t.Setenv(catchUpSwitch, "1")
	s := newCatchUpStand(t)
	assert.Contains(t, s.offer, playoutDelayURI)
	_, _, carried := s.next()
	assert.False(t, carried, "the delay of the picture stays with the page until a catch-up is asked")

	require.True(t, s.b.CatchUp("v0"))
	lo, hi, carried := s.next()
	require.True(t, carried)
	assert.Equal(t, [2]int{0, 0}, [2]int{lo, hi}, "the pulse: show at once")

	s.later(catchUpPulse + 100*time.Millisecond)
	lo, hi, carried = s.next()
	require.True(t, carried, "the browser keeps the last delay it was told: the pulse has to be taken back in words")
	assert.Equal(t, 0, lo)
	assert.GreaterOrEqual(t, hi, 10_000, "no cap on the page's own buffer after the pulse")
}

func TestCatchUp_NotOftenAndOnlyForAWatchedPicture(t *testing.T) {
	t.Setenv(catchUpSwitch, "1")
	s := newCatchUpStand(t)
	assert.False(t, s.b.CatchUp("v0"), "nothing plays on the slot")
	s.next()
	for _, slot := range []string{"v1", "a0", "p0", "w0", "nope", ""} {
		assert.False(t, s.b.CatchUp(slot), slot)
	}
	require.True(t, s.b.CatchUp("v0"))
	s.later(catchUpGap - time.Second)
	assert.False(t, s.b.CatchUp("v0"), "not sooner than the gap")
	s.later(time.Second)
	assert.True(t, s.b.CatchUp("v0"))
}
