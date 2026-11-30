package media

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A stream forgotten and then watched again is a live stream: its book is kept once more.
func TestMediaDispatcher_StreamWatchedAgainKeepsItsBook(t *testing.T) {
	bcast, self := pid(1), pid(2)
	key := newKey(t)
	engine := tree.NewStreamTreeEngine()
	engine.ApplyManifest(&tree.StreamManifest{
		StreamID: "s1", Broadcaster: bcast, Epoch: 2, Subscribers: []types.PeerID{self},
		ParentMap:        map[types.PeerID]types.PeerID{self: bcast},
		DistributionTree: map[types.PeerID][]types.PeerID{bcast: {self}},
	})
	d := NewMediaDispatcher(self, &mockSender{}, &mockConsumer{}, engine)
	defer d.Close()
	require.NoError(t, d.SetRoomKey(key))

	send := func(seq uint32) {
		frags, err := SealUnit(&MediaPacket{Kind: FrameVideo, Seq: seq, Broadcaster: bcast, StreamID: "s1", Payload: bytes.Repeat([]byte{byte(seq)}, 200)}, key)
		require.NoError(t, err)
		for _, f := range frags {
			require.NoError(t, d.ProcessIncomingVideo(f, bcast))
		}
	}

	d.SetStreamWatching("s1", true)
	send(1)
	require.Equal(t, uint64(1), d.StreamStats()["s1"].Delivered)

	d.SetStreamWatching("s1", false)
	d.ForgetStream("s1")
	require.NotContains(t, d.StreamStats(), "s1")

	d.SetStreamWatching("s1", true)
	send(2)
	assert.Equal(t, uint64(1), d.StreamStats()["s1"].Delivered, "the stream watched again keeps no book")
}

// Counting a NACK of a forgotten stream must not bring its book back. This is the dispatcher's own
// contract: the call layer serves NACKs and closes streams under one lock, so there the two do not
// cross.
func TestMediaDispatcher_LateNackDoesNotResurrectBook(t *testing.T) {
	bcast, self, child := pid(1), pid(2), pid(3)
	engine := tree.NewStreamTreeEngine()
	engine.ApplyManifest(&tree.StreamManifest{
		StreamID: "s1", Broadcaster: bcast, Epoch: 2, Subscribers: []types.PeerID{self, child},
		ParentMap:        map[types.PeerID]types.PeerID{self: bcast, child: self},
		DistributionTree: map[types.PeerID][]types.PeerID{bcast: {self}, self: {child}},
	})
	d := NewMediaDispatcher(self, &mockSender{}, nil, engine)
	defer d.Close()

	d.ForgetStream("s1")
	require.NotEmpty(t, d.ServeNack(child, "s1", []NackEntry{{Seq: 7}}),
		"the NACK must reach the counting step, or the test proves nothing")
	assert.NotContains(t, d.StreamStats(), "s1", "a late NACK resurrected the book of a forgotten stream")
}

// A capture's frame (or sound) already past the call layer's "do we broadcast this" check may reach
// the dispatcher after the stream was stopped: it must neither bring the book back nor make the
// stream live again. Only the room registering the ID again does that.
func TestMediaDispatcher_LateLocalUnitDoesNotResurrectBook(t *testing.T) {
	d := NewMediaDispatcher(pid(1), &mockSender{}, nil, tree.NewStreamTreeEngine())
	defer d.Close()
	require.NoError(t, d.SetRoomKey(newKey(t)))

	require.NoError(t, d.BroadcastLocalVideo("s1", []byte("frame")))
	require.NoError(t, d.BroadcastLocalStreamAudio("s1", []byte("opus")))
	require.Contains(t, d.StreamStats(), "s1")
	d.ForgetStream("s1")

	require.NoError(t, d.BroadcastLocalVideo("s1", []byte("late frame")))
	assert.NotContains(t, d.StreamStats(), "s1", "a late frame resurrected the book of a stopped stream")
	require.NoError(t, d.BroadcastLocalStreamAudio("s1", []byte("late opus")))
	assert.NotContains(t, d.StreamStats(), "s1", "late sound resurrected the book of a stopped stream")

	d.OpenStream("s1")
	require.NoError(t, d.BroadcastLocalVideo("s1", []byte("frame of the new share")))
	require.NoError(t, d.BroadcastLocalStreamAudio("s1", []byte("opus of the new share")))
	assert.Equal(t, uint64(1), d.StreamStats()["s1"].UnitsSent, "the stream opened again keeps no book")
	assert.Equal(t, uint64(1), d.StreamStats()["s1"].SoundSent, "the stream opened again keeps no book of its sound")
}

// A unit that read "watching" before the stream was unwatched or forgotten is still being handled
// when the stream's meter is dropped: counting it must not bring the meter back, or the node would
// report on a stream it does not watch for the rest of the call.
func TestMediaDispatcher_InFlightUnitDoesNotResurrectMeter(t *testing.T) {
	for name, stop := range map[string]func(*MediaDispatcher){
		"unwatched": func(d *MediaDispatcher) { d.SetStreamWatching("s1", false) },
		"forgotten": func(d *MediaDispatcher) { d.ForgetStream("s1") },
	} {
		t.Run(name, func(t *testing.T) {
			bcast, self := pid(1), pid(2)
			key := newKey(t)
			engine := tree.NewStreamTreeEngine()
			engine.ApplyManifest(&tree.StreamManifest{
				StreamID: "s1", Broadcaster: bcast, Epoch: 2, Subscribers: []types.PeerID{self},
				ParentMap:        map[types.PeerID]types.PeerID{self: bcast},
				DistributionTree: map[types.PeerID][]types.PeerID{bcast: {self}},
			})
			d := NewMediaDispatcher(self, &mockSender{}, &mockConsumer{}, engine)
			defer d.Close()
			require.NoError(t, d.SetRoomKey(key))
			send := func(seq uint32) {
				frags, err := SealUnit(&MediaPacket{Kind: FrameVideo, Seq: seq, Broadcaster: bcast, StreamID: "s1", Payload: bytes.Repeat([]byte{byte(seq)}, 200)}, key)
				require.NoError(t, err)
				for _, f := range frags {
					require.NoError(t, d.ProcessIncomingVideo(f, bcast))
				}
			}

			d.SetStreamWatching("s1", true)
			send(1)
			require.Contains(t, d.StreamFeedback(time.Second), "s1", "a watched stream has a meter")

			stopped := false
			d.beforeRx = func(string) { // runs after the unit read "watching", before it is metered
				stop(d)
				stopped = true
			}
			send(2)
			require.True(t, stopped, "the unit never reached the meter, so the test proves nothing")
			assert.NotContains(t, d.StreamFeedback(time.Second), "s1", "an in-flight unit resurrected the meter")
		})
	}
}

// The IDs a dispatcher is told to forget come from other members too (a stream close carries any
// string), so what it remembers of them is bounded: the newest ones, and none longer than a unit on
// the wire can name.
func TestMediaDispatcher_ForgottenStreamsAreBounded(t *testing.T) {
	d := NewMediaDispatcher(pid(1), &mockSender{}, nil, tree.NewStreamTreeEngine())
	defer d.Close()
	require.NoError(t, d.SetRoomKey(newKey(t)))

	d.ForgetStream(strings.Repeat("x", MaxStreamIDLen+1))
	assert.Empty(t, d.forgotten, "an ID no unit can carry is remembered")

	const many = 4 * maxForgotten
	for i := range many {
		d.ForgetStream("s" + strconv.Itoa(i))
		d.ForgetStream("s" + strconv.Itoa(i)) // a stream closed twice takes one place
		if i%3 == 0 {
			d.OpenStream("s" + strconv.Itoa(i)) // and one registered again gives its place back
		}
		require.LessOrEqual(t, len(d.forgotten), maxForgotten, "after %d streams", i+1)
	}
	d.ForgetStream("one more") // the last turn of the loop may have given its place back
	assert.Len(t, d.forgotten, maxForgotten, "places given back or taken twice shrink what is remembered")

	for i := many - 20; i < many; i++ {
		if i%3 == 0 {
			continue
		}
		id := "s" + strconv.Itoa(i)
		require.NoError(t, d.BroadcastLocalVideo(id, []byte("late frame")))
		assert.NotContains(t, d.StreamStats(), id, "a stream forgotten a moment ago is no longer held back")
	}
}

// Every place that writes per-stream state when it first needs it takes a forgotten stream as
// ended: a tick, a timer or a frame that was on its way leaves nothing behind. Each of them is shown
// to write before ForgetStream, so that the check after it says something.
func TestMediaDispatcher_LazyWritersLeaveNothingOfAForgottenStream(t *testing.T) {
	bcast, self, child := pid(1), pid(2), pid(3)
	engine := tree.NewStreamTreeEngine()
	engine.ApplyManifest(&tree.StreamManifest{
		StreamID: "s1", Broadcaster: bcast, Epoch: 2, Subscribers: []types.PeerID{self, child},
		ParentMap:        map[types.PeerID]types.PeerID{self: bcast, child: self},
		DistributionTree: map[types.PeerID][]types.PeerID{bcast: {self}, self: {child}},
	})
	d := NewMediaDispatcher(self, &mockSender{}, nil, engine)
	defer d.Close()
	marked := layeredFrames(t, 1)[0]
	pulse := (&MediaPacket{Kind: FramePulse, Broadcaster: bcast, StreamID: "s1", FragCount: 1}).Encode()

	writers := []struct {
		name  string
		write func()
		kept  func() bool // d.mu is held
	}{
		{"forwarding", func() { d.markForwarded("s1", time.Now()) }, func() bool { _, ok := d.lastForward["s1"]; return ok }},
		{"idle pulse", func() { d.sendPulses(time.Now()) }, func() bool { _, ok := d.lastForward["s1"]; return ok }},
		{"keyframe request", func() { d.WantKeyframe("s1") }, func() bool { _, ok := d.keyWanted["s1"]; return ok }},
		{"feeder check", func() { d.fromFeeder("s1", bcast, time.Now()) }, func() bool { _, ok := d.feeders["s1"]; return ok }},
		{"frame from the feeder", func() { require.NoError(t, d.ProcessIncomingVideo(pulse, bcast)) },
			func() bool { _, ok := d.lastFromFeeder[linkKey{"s1", bcast}]; return ok }},
		{"NACK upstream", func() { require.Len(t, d.holdoff("s1", []NackEntry{{Seq: 7}}, time.Now()), 1) },
			func() bool { _, ok := d.nackAsked[ringKey{"s1", 7}]; return ok }},
		{"layer counts", func() { d.countLayers("s1", 1, marked) }, func() bool { _, ok := d.layerCount["s1"]; return ok }},
	}
	kept := func(f func() bool) bool {
		d.mu.RLock()
		defer d.mu.RUnlock()
		return f()
	}
	for _, w := range writers {
		w.write()
		require.True(t, kept(w.kept), "%s writes nothing even for a live stream", w.name)
	}

	d.ForgetStream("s1")
	for _, w := range writers {
		w.write()
		assert.False(t, kept(w.kept), "%s brought state of a forgotten stream back", w.name)
	}
	assert.False(t, d.WantKeyframe("s1"), "a keyframe is asked of a stream that ended")
}
