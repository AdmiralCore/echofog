package media

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/videolayer"
)

// agedOutbox is an outbox of one peer whose worker is stuck in the sender after its first packet, so a test can
// fill the queue with packets of a chosen age and take them through the age rule itself.
func agedOutbox(t *testing.T) (*Outbox, *peerQueue, types.PeerID) {
	t.Helper()
	snd := &blockedSender{release: make(chan struct{})}
	o := NewOutbox(snd)
	t.Cleanup(func() { close(snd.release); o.Close() })
	peer := types.PeerID{7}
	require.True(t, o.SendVideo(peer, VideoT0, 1, transport.MediaVideo, stamped(0)))
	require.Eventually(t, func() bool { return o.queue(peer).video.len() == 0 }, 2*time.Second, time.Millisecond,
		"the worker did not pick the plug packet up")
	return o, o.queue(peer), peer
}

func putAged(q *peerQueue, class VideoClass, frame uint64, age time.Duration) {
	q.video.put(videoItem{outFrame: outFrame{transport.MediaVideo, stamped(byte(class))}, at: time.Now().Add(-age),
		class: class, frame: frame})
}

// A flush asks for a keyframe, but a peer whose queue is flushed again inside flushGap does not ask again
// (the encoder is not made to cut a keyframe more than once a second for one blocked peer).
func TestFlushHandlerIsHeldToOnceASecondPerPeer(t *testing.T) {
	o, q, peer := agedOutbox(t)
	var asked atomic.Int32
	o.SetFlushHandler(func(types.PeerID) { asked.Add(1) })

	flush := func() {
		putAged(q, VideoT0, 10, 700*time.Millisecond) // the base layer older than two limits (500 ms)
		_, ok := o.nextVideo(peer, q)
		require.True(t, ok || q.video.len() == 0)
	}
	flush()
	require.EqualValues(t, 1, asked.Load(), "a flush asks for a keyframe")
	require.EqualValues(t, 1, o.Stats().Flushes)

	flush()
	require.EqualValues(t, 2, o.Stats().Flushes, "the second queue was flushed too")
	require.EqualValues(t, 1, asked.Load(), "a second flush inside a second asked again")

	q.lastFlush = time.Now().Add(-flushGap - time.Millisecond)
	flush()
	require.EqualValues(t, 2, asked.Load(), "a flush a second after the last one asks again")
}

// Packets of T2 that waited past the limit are cut and counted: AgedT2 is what the call's stats and the log say.
func TestAgedT2PacketsAreCountedWhenCut(t *testing.T) {
	o, q, peer := agedOutbox(t)
	for i := 0; i < 5; i++ {
		putAged(q, VideoT2, uint64(20+i), 300*time.Millisecond) // past 250 ms, short of 500 ms
	}
	putAged(q, VideoT0, 30, 300*time.Millisecond)
	it, ok := o.nextVideo(peer, q)
	require.True(t, ok)
	require.Equal(t, VideoT0, it.class, "the base layer is what is left to send")
	st := o.Stats()
	require.EqualValues(t, 5, st.AgedT2, "the five old T2 packets were cut and counted")
	require.EqualValues(t, 0, st.AgedT1)
	require.EqualValues(t, 0, st.Flushes)
}

// A parity goes in the queue layer of its group: cut with that layer, not with another.
func TestParityIsQueuedInTheLayerOfItsGroup(t *testing.T) {
	require.Equal(t, VideoT0, parityVideoClass(capBase), "base parity")
	require.Equal(t, VideoT1, parityVideoClass(capMid), "middle layer parity")
	require.Equal(t, VideoT2, parityVideoClass(capAll), "upper layer parity")
}

// A keyframe is base-layer video whatever TID its packets carry: it is never cut for age as an upper layer.
func TestKeyframeIsT0WhateverItsTID(t *testing.T) {
	for _, tid := range []uint8{0, 1, 2} {
		u := unitLayer{marked: true, mark: videolayer.Mark{TID: tid, Key: true}}
		require.Equal(t, VideoT0, u.videoClass(), "keyframe with TID %d", tid)
	}
	require.Equal(t, VideoT2, unitLayer{marked: true, mark: videolayer.Mark{TID: 2}}.videoClass(), "a T2 frame that is no keyframe")
	require.Equal(t, VideoT1, unitLayer{marked: true, mark: videolayer.Mark{TID: 1}}.videoClass())
	require.Equal(t, VideoT0, unitLayer{}.videoClass(), "an unmarked unit")
}

// A keyframe queued as T0 survives an age cut that takes the old T2 around it.
func TestOldKeyframeIsNotCutByAge(t *testing.T) {
	o, q, peer := agedOutbox(t)
	key := unitLayer{marked: true, mark: videolayer.Mark{TID: 2, Key: true}}
	putAged(q, key.videoClass(), 40, 300*time.Millisecond)
	putAged(q, VideoT2, 41, 300*time.Millisecond)
	it, ok := o.nextVideo(peer, q)
	require.True(t, ok)
	require.Equal(t, uint64(40), it.frame, "the keyframe was cut for age")
	require.EqualValues(t, 1, o.Stats().AgedT2, "the T2 frame next to it was")
}

// A peer on a direct path gets 150 ms, a relayed one 250 ms, and until the call says so the safe one.
func TestAgeLimitFollowsTheCallsFunction(t *testing.T) {
	o := NewOutbox(&blockedSender{release: make(chan struct{})})
	defer o.Close()
	a, b := types.PeerID{1}, types.PeerID{2}
	require.Equal(t, AgeLimitRelay, o.AgeLimitFor(a))
	o.SetAgeLimit(func(p types.PeerID) time.Duration {
		if p == a {
			return AgeLimitDirect
		}
		return AgeLimitRelay
	})
	require.Equal(t, 150*time.Millisecond, o.AgeLimitFor(a))
	require.Equal(t, 250*time.Millisecond, o.AgeLimitFor(b))
}
