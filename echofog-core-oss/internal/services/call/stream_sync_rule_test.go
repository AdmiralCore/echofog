package call

import (
	"crypto/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/internal/testutil"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// What ends a stream at a member (docs/protocol/v2/drafts/stream-sync-order.md): its stream_close, or,
// when that was lost, at least three heartbeats in a row of the coordinator it follows that do not
// list it, over at least two seconds. A room_sync ends nothing.

// testClock is the clock of one manager: the real one, moved forward by the test.
type testClock struct{ ahead atomic.Int64 }

func (c *testClock) now() time.Time          { return time.Now().Add(time.Duration(c.ahead.Load())) }
func (c *testClock) advance(d time.Duration) { c.ahead.Add(int64(d)) }

// clockedRoom is newRoom with a clock the test moves, set before a manager starts.
func clockedRoom(t *testing.T, n int) (*mesh, []*testNode, []*testClock) {
	t.Helper()
	m := newMesh()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	nodes := make([]*testNode, n)
	clocks := make([]*testClock, n)
	for i := range nodes {
		s := newTestSigner()
		cm := newCallManager(meshPort{m, s.id()}, s, s.id())
		clocks[i] = &testClock{}
		cm.now = clocks[i].now
		log := &mediaLog{units: make(map[string]map[uint32]bool)}
		cm.OnMedia = log.tap
		nodes[i] = &testNode{cm: cm, id: s.id(), log: log}
		m.mu.Lock()
		m.nodes[s.id()] = cm
		m.mu.Unlock()
	}
	for _, nd := range nodes {
		require.NoError(t, nd.cm.JoinRoom("room-1", nodes[0].id, key, tree.PeerNodeProfile{UploadKbps: 40000, MaxRelayChildren: 4}))
	}
	t.Cleanup(func() {
		for _, nd := range nodes {
			_ = nd.cm.LeaveRoom()
		}
	})
	require.Eventually(t, func() bool { return roomConverged(nodes, nil) }, testutil.Slow(5*time.Second), 20*time.Millisecond, "room did not form")
	return m, nodes, clocks
}

// muteCoordinator loses the coordinator's own heartbeats and room syncs on their way to a member,
// so that only the test's heartbeats reach it.
func muteCoordinator(m *mesh, coord, member *testNode) {
	m.mu.Lock()
	m.dropTo = func(from, to types.PeerID, _ transport.Kind, payload []byte) bool {
		return from == coord.id && to == member.id &&
			(signalIs(payload, signaling.ActionCoordinatorHeartbeat) || signalIs(payload, signaling.ActionRoomSync))
	}
	m.mu.Unlock()
	time.Sleep(testutil.Slow(100 * time.Millisecond)) // what was already on its way arrives
}

// fromCoordinator hands a member a signal the coordinator signed now.
func fromCoordinator(t *testing.T, coord, member *testNode, action signaling.SignalAction, payload any) {
	t.Helper()
	coord.cm.mu.Lock()
	raw, err := coord.cm.encodeLocked(coord.cm.activeRoom, action, payload)
	coord.cm.mu.Unlock()
	require.NoError(t, err)
	require.NoError(t, member.cm.handleIncomingSignaling(raw, coord.id))
}

// beat is a heartbeat of the coordinator as it would send it now, without the named streams.
func beat(t *testing.T, coord, member *testNode, without ...string) {
	t.Helper()
	coord.cm.mu.Lock()
	hb := coord.cm.coordinatorHeartbeatLocked(coord.cm.activeRoom)
	coord.cm.mu.Unlock()
	for _, id := range without {
		delete(hb.Streams, id)
	}
	fromCoordinator(t, coord, member, signaling.ActionCoordinatorHeartbeat, hb)
}

func held(nd *testNode, streamID string) bool {
	wanted, plays, known := streamAt(nd, streamID)
	return wanted && plays && known
}

func gone(nd *testNode, streamID string) bool {
	wanted, plays, known := streamAt(nd, streamID)
	return !wanted && !plays && !known
}

// watched is a room of two with a stream of the coordinator that the other member watches and no
// longer hears the coordinator's heartbeats of.
func watched(t *testing.T) (coord, viewer *testNode, clock *testClock) {
	t.Helper()
	m, nodes, clocks := clockedRoom(t, 2)
	coord, viewer = nodes[0], nodes[1]
	var seq uint32
	startAndWatch(t, coord, viewer, "screen_1", &seq)
	muteCoordinator(m, coord, viewer)
	require.True(t, held(viewer, "screen_1"))
	return coord, viewer, clocks[1]
}

func TestStreamSync_OneOldHeartbeatClosesNothing(t *testing.T) {
	coord, viewer, clock := watched(t)
	beat(t, coord, viewer, "screen_1")
	clock.advance(time.Minute)
	assert.True(t, held(viewer, "screen_1"), "one heartbeat without the stream ended it")
}

func TestStreamSync_ManyHeartbeatsWithinTwoSecondsCloseNothing(t *testing.T) {
	coord, viewer, clock := watched(t)
	for range 5 {
		beat(t, coord, viewer, "screen_1")
		clock.advance(300 * time.Millisecond)
	}
	require.True(t, held(viewer, "screen_1"), "heartbeats without the stream over less than two seconds ended it")

	clock.advance(time.Second)
	beat(t, coord, viewer, "screen_1")
	assert.True(t, gone(viewer, "screen_1"), "the stream the coordinator stopped listing is still here")
}

// Two heartbeats are not three, and no number of seconds without any heartbeat ends a stream.
func TestStreamSync_SilenceClosesNothing(t *testing.T) {
	coord, viewer, clock := watched(t)
	beat(t, coord, viewer, "screen_1")
	clock.advance(3 * time.Second)
	beat(t, coord, viewer, "screen_1")
	require.True(t, held(viewer, "screen_1"), "two heartbeats ended the stream")

	clock.advance(time.Hour)
	require.Never(t, func() bool { return !held(viewer, "screen_1") }, testutil.Slow(300*time.Millisecond), 20*time.Millisecond,
		"silence ended the stream")

	beat(t, coord, viewer, "screen_1")
	assert.True(t, gone(viewer, "screen_1"), "the third heartbeat without the stream left it here")
}

// Anything that says the stream is there starts the count again.
func TestStreamSync_AConfirmationStartsTheCountAgain(t *testing.T) {
	manifest := func(t *testing.T, coord *testNode) *tree.StreamManifest {
		sm, ok := coord.cm.StreamTree("screen_1")
		require.True(t, ok)
		return sm
	}
	announce := func(coord *testNode) signaling.StreamAnnouncePayload {
		coord.cm.mu.RLock()
		defer coord.cm.mu.RUnlock()
		return coord.cm.activeRoom.announces["screen_1"]
	}
	for name, confirm := range map[string]func(t *testing.T, coord, viewer *testNode){
		"a heartbeat that lists it": func(t *testing.T, coord, viewer *testNode) { beat(t, coord, viewer) },
		"a tree update": func(t *testing.T, coord, viewer *testNode) {
			fromCoordinator(t, coord, viewer, signaling.ActionStreamTreeUpdate, manifest(t, coord))
		},
		"an announcement": func(t *testing.T, coord, viewer *testNode) {
			fromCoordinator(t, coord, viewer, signaling.ActionStreamAnnounce, announce(coord))
		},
		"a room sync that lists it": func(t *testing.T, coord, viewer *testNode) {
			coord.cm.mu.RLock()
			rs := signaling.RoomSyncPayload{Voice: coord.cm.activeRoom.VoiceManifest, Streams: coord.cm.activeRoom.StreamEngine.Snapshot()}
			coord.cm.mu.RUnlock()
			fromCoordinator(t, coord, viewer, signaling.ActionRoomSync, rs)
		},
	} {
		t.Run(name, func(t *testing.T) {
			coord, viewer, clock := watched(t)
			beat(t, coord, viewer, "screen_1")
			clock.advance(1500 * time.Millisecond)
			beat(t, coord, viewer, "screen_1")
			confirm(t, coord, viewer)
			clock.advance(1500 * time.Millisecond)
			beat(t, coord, viewer, "screen_1")
			clock.advance(1500 * time.Millisecond)
			beat(t, coord, viewer, "screen_1")
			assert.True(t, held(viewer, "screen_1"), "the count went on over %s", name)

			clock.advance(time.Second)
			beat(t, coord, viewer, "screen_1")
			assert.True(t, gone(viewer, "screen_1"), "the count did not start again after %s", name)
		})
	}
}

// A room sync older than the end of a stream does not bring it back; the coordinator starting the
// same ID again does.
func TestStreamSync_AnOlderRoomSyncDoesNotBringBackAnEndedStream(t *testing.T) {
	_, nodes, _ := clockedRoom(t, 2)
	coord, viewer := nodes[0], nodes[1]
	var announced sync.Map
	viewer.cm.mu.Lock()
	viewer.cm.OnStreamAnnounced = func(streamID string, _ types.PeerID, _ string, _ int) { announced.Store(streamID, true) }
	viewer.cm.mu.Unlock()
	var seq uint32
	startAndWatch(t, coord, viewer, "screen_1", &seq)

	coord.cm.mu.RLock()
	older := signaling.RoomSyncPayload{Voice: coord.cm.activeRoom.VoiceManifest, Streams: coord.cm.activeRoom.StreamEngine.Snapshot()}
	for _, a := range coord.cm.activeRoom.announces {
		older.Announces = append(older.Announces, a)
	}
	coord.cm.mu.RUnlock()
	require.Len(t, older.Streams, 1)

	require.NoError(t, coord.cm.StopScreenShare("screen_1"))
	streamEnded(t, viewer, "screen_1", "the closed stream is still at the viewer")
	announced.Delete("screen_1")

	fromCoordinator(t, coord, viewer, signaling.ActionRoomSync, older)
	_, _, known := streamAt(viewer, "screen_1")
	assert.False(t, known, "an older room sync brought the ended stream back")
	viewer.cm.mu.RLock()
	_, kept := viewer.cm.activeRoom.announces["screen_1"]
	viewer.cm.mu.RUnlock()
	assert.False(t, kept, "an older room sync brought the announcement of an ended stream back")
	_, told := announced.Load("screen_1")
	assert.False(t, told, "the app was told of an ended stream again")

	q, err := tree.QualityByID("720p30")
	require.NoError(t, err)
	require.NoError(t, coord.cm.StartStream("screen_1", "screen", q))
	require.Eventually(t, func() bool {
		_, _, known := streamAt(viewer, "screen_1")
		return known
	}, testutil.Slow(5*time.Second), 20*time.Millisecond, "the stream started again under its ID does not reach the viewer")
	require.NoError(t, viewer.cm.WatchStream("screen_1"))
	waitInStreamTree(t, viewer, "screen_1")
	keepsPlaying(t, coord, viewer, "screen_1", &seq)
}

// A coordinator that does not know a stream (it took the call over without it) is told again by the
// broadcaster, and the viewer goes on watching: also when its tree of the stream is further along
// than the one the coordinator starts anew. The new registration's tree is counted from above the old
// one, so it is taken at once and never has the old one's epoch with another tree under it. A
// coordinator whose clock is behind that of the one that registered the stream before counts from
// below it: its tree is taken once the heartbeats have said so long enough.
func TestStreamSync_AStreamTheCoordinatorLacksComesBackAndKeepsItsViewer(t *testing.T) {
	t.Run("counted from above the old tree", func(t *testing.T) { streamComesBack(t, 0) })
	t.Run("a coordinator with an earlier clock", func(t *testing.T) { streamComesBack(t, time.Hour) })
}

// streamComesBack has the coordinator lose a stream it registered while its clock was ahead by this.
func streamComesBack(t *testing.T, wasAhead time.Duration) {
	_, nodes, clocks := clockedRoom(t, 3)
	coord, broadcaster, viewer := nodes[0], nodes[1], nodes[2]
	clocks[0].advance(wasAhead)
	var seq uint32
	startAndWatch(t, broadcaster, viewer, "screen_1", &seq)
	for range 3 { // the tree moves on: its epoch grows well past a new registration's
		require.NoError(t, viewer.cm.UnwatchStream("screen_1"))
		require.Eventually(t, func() bool {
			sm, ok := viewer.cm.StreamTree("screen_1")
			if !ok {
				return false
			}
			_, attached := sm.ParentMap[viewer.id]
			return !attached
		}, testutil.Slow(5*time.Second), 20*time.Millisecond, "the viewer did not leave the tree")
		require.NoError(t, viewer.cm.WatchStream("screen_1"))
		waitInStreamTree(t, viewer, "screen_1")
	}
	require.True(t, keepsPlaying(t, broadcaster, viewer, "screen_1", &seq))
	before, ok := viewer.cm.StreamTree("screen_1")
	require.True(t, ok)

	clocks[0].advance(-wasAhead)
	coord.cm.mu.Lock()
	coord.cm.activeRoom.StreamEngine.UnregisterStream("screen_1")
	delete(coord.cm.activeRoom.announces, "screen_1")
	coord.cm.mu.Unlock()

	var lostWatch atomic.Bool
	require.Eventually(t, func() bool {
		if wanted, _, _ := streamAt(viewer, "screen_1"); !wanted {
			lostWatch.Store(true)
		}
		theirs, ok1 := coord.cm.StreamTree("screen_1")
		ours, ok2 := viewer.cm.StreamTree("screen_1")
		if !ok1 || !ok2 || theirs.Epoch != ours.Epoch {
			return false
		}
		_, attached := ours.ParentMap[viewer.id]
		return attached
	}, testutil.Slow(12*time.Second), 20*time.Millisecond, "the viewer does not have the coordinator's new tree of the stream")
	after, ok := viewer.cm.StreamTree("screen_1")
	require.True(t, ok)
	if wasAhead == 0 {
		assert.Greater(t, after.Epoch, before.Epoch, "the new tree is not counted from above the old one")
	} else {
		assert.Less(t, after.Epoch, before.Epoch, "the earlier clock did not count from below: the test proves nothing")
	}
	assert.False(t, lostWatch.Load(), "the viewer lost its watch on the way")
	assert.True(t, held(viewer, "screen_1"))
	keepsPlaying(t, broadcaster, viewer, "screen_1", &seq)
}

// A broadcaster asks to register a stream the heartbeat lacks at once, but not more often than once
// in two seconds, and does not end its own stream over it, however long it is not listed.
func TestStreamSync_TheBroadcasterAsksAgainAtMostEveryTwoSeconds(t *testing.T) {
	m, nodes, clocks := clockedRoom(t, 2)
	coord, broadcaster, clock := nodes[0], nodes[1], clocks[1]
	q, err := tree.QualityByID("720p30")
	require.NoError(t, err)
	require.NoError(t, broadcaster.cm.StartStream("screen_1", "screen", q))
	require.Eventually(t, func() bool {
		_, ok := broadcaster.cm.StreamTree("screen_1")
		return ok
	}, testutil.Slow(5*time.Second), 20*time.Millisecond, "the stream was not registered")
	muteCoordinator(m, coord, broadcaster)
	var closed atomic.Bool // ending it would be undone at once by the registration: watch for the end itself
	broadcaster.cm.mu.Lock()
	broadcaster.cm.OnStreamClosed = func(string) { closed.Store(true) }
	broadcaster.cm.mu.Unlock()

	var asked atomic.Int32
	m.mu.Lock()
	m.tap = func(from, to types.PeerID, _ transport.Kind, payload []byte) {
		if from == broadcaster.id && to == coord.id && signalIs(coord.cm.peekSignal(from, payload), signaling.ActionStreamRegister) {
			asked.Add(1)
		}
	}
	// the coordinator never takes it: its answer would say the stream is there and start counts again
	muted := m.dropTo
	m.dropTo = func(from, to types.PeerID, k transport.Kind, payload []byte) bool {
		return from == broadcaster.id && to == coord.id && signalIs(payload, signaling.ActionStreamRegister) || muted(from, to, k, payload)
	}
	m.mu.Unlock()
	sent := func(want int32, why string) {
		t.Helper()
		if want > 0 {
			require.Eventually(t, func() bool { return asked.Load() >= want }, testutil.Slow(2*time.Second), 10*time.Millisecond, why)
		}
		time.Sleep(testutil.Slow(100 * time.Millisecond)) // signals leave through the outbox
		require.Equal(t, want, asked.Load(), why)
	}

	beat(t, coord, broadcaster, "screen_1")
	sent(0, "asked again right after the registration")
	clock.advance(2 * time.Second)
	beat(t, coord, broadcaster, "screen_1")
	sent(1, "did not ask again for a stream the heartbeat lacks")
	for range 3 { // under -race the waits above are real time too: keep well short of two seconds
		clock.advance(300 * time.Millisecond)
		beat(t, coord, broadcaster, "screen_1")
	}
	sent(1, "asked again within two seconds")
	clock.advance(1100 * time.Millisecond)
	beat(t, coord, broadcaster, "screen_1")
	sent(2, "did not ask again after two seconds")

	// the two seconds are between askings of one coordinator: another one is told at once
	broadcaster.cm.mu.Lock()
	broadcaster.cm.judgeStreamsLocked(broadcaster.cm.activeRoom, newTestSigner().id(), signaling.CoordinatorHeartbeatPayload{}, broadcaster.cm.now())
	broadcaster.cm.unlockAndFlush()
	sent(3, "a new coordinator that lacks our stream was not told at once")

	assert.False(t, closed.Load(), "the broadcaster ended its own stream because the coordinator lacks it")
}

// The count is the followed coordinator's: heartbeats of the one before add nothing to the next one's.
func TestStreamSync_AnotherCoordinatorStartsTheCountAgain(t *testing.T) {
	coord, viewer, clock := watched(t)
	coord.cm.mu.Lock()
	hb := coord.cm.coordinatorHeartbeatLocked(coord.cm.activeRoom)
	coord.cm.mu.Unlock()
	delete(hb.Streams, "screen_1")
	judge := func(from types.PeerID) {
		viewer.cm.mu.Lock()
		viewer.cm.judgeStreamsLocked(viewer.cm.activeRoom, from, hb, viewer.cm.now())
		viewer.cm.unlockAndFlush()
	}

	before := newTestSigner().id()
	judge(before)
	clock.advance(1500 * time.Millisecond)
	judge(before)
	clock.advance(1500 * time.Millisecond)
	judge(coord.id)
	assert.True(t, held(viewer, "screen_1"), "heartbeats of two coordinators were counted together")
}

// What ended here comes back when the coordinator goes on listing it. A member that closed a stream
// the coordinator never ended (it led a half of its own for a moment, or lost both floods of a new
// registration of the ID) would otherwise never learn it again. Heartbeats take the way a close takes,
// so it needs as many of them as closing does, and one without the stream starts the count again.
func TestStreamSync_AnEndedStreamTheCoordinatorKeepsListingComesBack(t *testing.T) {
	coord, viewer, clock := watched(t)
	for range 3 {
		beat(t, coord, viewer, "screen_1")
		clock.advance(1100 * time.Millisecond)
	}
	require.True(t, gone(viewer, "screen_1"))
	coord.cm.mu.RLock()
	rs := signaling.RoomSyncPayload{Voice: coord.cm.activeRoom.VoiceManifest, Streams: coord.cm.activeRoom.StreamEngine.Snapshot()}
	coord.cm.mu.RUnlock()
	known := func() bool {
		fromCoordinator(t, coord, viewer, signaling.ActionRoomSync, rs)
		_, _, k := streamAt(viewer, "screen_1")
		return k
	}

	beat(t, coord, viewer)
	clock.advance(2500 * time.Millisecond)
	beat(t, coord, viewer)
	require.False(t, known(), "two heartbeats that list an ended stream let a room sync bring it back")
	beat(t, coord, viewer, "screen_1")
	beat(t, coord, viewer)
	clock.advance(1500 * time.Millisecond)
	beat(t, coord, viewer)
	require.False(t, known(), "a heartbeat without the stream did not start the count again")

	clock.advance(time.Second)
	beat(t, coord, viewer)
	assert.True(t, known(), "a stream the coordinator keeps listing never comes back")
}

// A count does not go on across a change of the lead, also when the same coordinator leads again.
func TestStreamSync_ACountDoesNotOutliveAChangeOfTheLead(t *testing.T) {
	coord, viewer, clock := watched(t)
	beat(t, coord, viewer, "screen_1")
	clock.advance(1500 * time.Millisecond)
	beat(t, coord, viewer, "screen_1")

	viewer.cm.mu.Lock()
	room := viewer.cm.activeRoom
	epoch := room.Epoch
	viewer.cm.setCoordinatorLocked(room, viewer.id, epoch, viewer.cm.now())
	viewer.cm.setCoordinatorLocked(room, coord.id, epoch, viewer.cm.now())
	viewer.cm.unlockAndFlush()

	clock.advance(1500 * time.Millisecond)
	beat(t, coord, viewer, "screen_1")
	assert.True(t, held(viewer, "screen_1"), "heartbeats from before the change of the lead were counted")
}

// ended is a watched room whose member has closed the stream the coordinator still has, and what it
// takes to ask whether a room_sync that lists the stream brings it back.
func ended(t *testing.T) (coord, viewer *testNode, clock *testClock, comesBack func() bool) {
	t.Helper()
	coord, viewer, clock = watched(t)
	for range 3 {
		beat(t, coord, viewer, "screen_1")
		clock.advance(1100 * time.Millisecond)
	}
	require.True(t, gone(viewer, "screen_1"))
	return coord, viewer, clock, func() bool {
		coord.cm.mu.RLock()
		rs := signaling.RoomSyncPayload{Voice: coord.cm.activeRoom.VoiceManifest, Streams: coord.cm.activeRoom.StreamEngine.Snapshot()}
		coord.cm.mu.RUnlock()
		fromCoordinator(t, coord, viewer, signaling.ActionRoomSync, rs)
		_, _, known := streamAt(viewer, "screen_1")
		return known
	}
}

func TestStreamSync_OneHeartbeatBringsNothingBack(t *testing.T) {
	coord, viewer, clock, comesBack := ended(t)
	beat(t, coord, viewer)
	_, _, known := streamAt(viewer, "screen_1")
	assert.False(t, known, "a heartbeat brought the stream back by itself")
	clock.advance(time.Minute)
	assert.False(t, comesBack(), "one heartbeat that lists an ended stream let a room sync bring it back")
}

// The heartbeats that bring a stream back are of the epoch the member is at; another epoch starts the
// count again.
func TestStreamSync_OnlyHeartbeatsOfTheEpochBringAStreamBack(t *testing.T) {
	coord, viewer, clock, comesBack := ended(t)
	coord.cm.mu.Lock()
	old := coord.cm.coordinatorHeartbeatLocked(coord.cm.activeRoom)
	coord.cm.mu.Unlock()
	old.Epoch--
	for range 4 {
		fromCoordinator(t, coord, viewer, signaling.ActionCoordinatorHeartbeat, old)
		clock.advance(1100 * time.Millisecond)
	}
	require.False(t, comesBack(), "heartbeats of an epoch gone by brought the stream back")

	beat(t, coord, viewer)
	clock.advance(1500 * time.Millisecond)
	beat(t, coord, viewer)
	_, before := roomEpoch(viewer)
	coord.cm.mu.Lock() // the voice tree is rebuilt, as on a join or a leave: the next epoch
	coord.cm.rebuildVoiceLocked(coord.cm.activeRoom, false)
	coord.cm.unlockAndFlush()
	require.Eventually(t, func() bool {
		_, now := roomEpoch(viewer)
		return now > before
	}, testutil.Slow(5*time.Second), 20*time.Millisecond, "the rebuilt voice tree did not reach the member")
	clock.advance(1500 * time.Millisecond)
	beat(t, coord, viewer)
	require.False(t, comesBack(), "the count went on into another epoch")

	for range 2 {
		clock.advance(1100 * time.Millisecond)
		beat(t, coord, viewer)
	}
	assert.True(t, comesBack(), "three heartbeats of the new epoch did not bring the stream back")
}

// Only the coordinator the member follows brings a stream back: a heartbeat of another member, which
// leads nobody, or of a stranger does not.
func TestStreamSync_NobodyElsesHeartbeatsBringAStreamBack(t *testing.T) {
	m, nodes, clocks := clockedRoom(t, 3)
	coord, viewer, other, clock := nodes[0], nodes[1], nodes[2], clocks[1]
	var seq uint32
	startAndWatch(t, coord, viewer, "screen_1", &seq)
	muteCoordinator(m, coord, viewer)
	for range 3 {
		beat(t, coord, viewer, "screen_1")
		clock.advance(1100 * time.Millisecond)
	}
	require.True(t, gone(viewer, "screen_1"))
	coord.cm.mu.RLock()
	rs := signaling.RoomSyncPayload{Voice: coord.cm.activeRoom.VoiceManifest, Streams: coord.cm.activeRoom.StreamEngine.Snapshot()}
	coord.cm.mu.RUnlock()
	_, epoch := roomEpoch(viewer)

	stranger := newTestSigner()
	claim := func(from types.PeerID) signaling.CoordinatorHeartbeatPayload {
		return signaling.CoordinatorHeartbeatPayload{Coordinator: from, Epoch: epoch, Members: 1, Streams: map[string]uint64{"screen_1": 1}}
	}
	for range 4 {
		other.cm.mu.Lock()
		raw, err := other.cm.encodeLocked(other.cm.activeRoom, signaling.ActionCoordinatorHeartbeat, claim(other.id))
		other.cm.mu.Unlock()
		require.NoError(t, err)
		require.NoError(t, viewer.cm.handleIncomingSignaling(raw, other.id))
		raw, err = signaling.EncodeSignedSignal(stranger, signaling.ActionCoordinatorHeartbeat, "room-1", stranger.id(), epoch, claim(stranger.id()))
		require.NoError(t, err)
		require.NoError(t, viewer.cm.handleIncomingSignaling(raw, stranger.id()))
		clock.advance(1100 * time.Millisecond)
	}
	lead, _ := roomEpoch(viewer)
	require.Equal(t, coord.id, lead, "the viewer follows another coordinator: the test proves nothing")
	fromCoordinator(t, coord, viewer, signaling.ActionRoomSync, rs)
	_, _, known := streamAt(viewer, "screen_1")
	require.False(t, known, "heartbeats of somebody else brought an ended stream back")

	for range 3 {
		beat(t, coord, viewer)
		clock.advance(1100 * time.Millisecond)
	}
	fromCoordinator(t, coord, viewer, signaling.ActionRoomSync, rs)
	_, _, known = streamAt(viewer, "screen_1")
	assert.True(t, known, "the coordinator's own heartbeats did not bring it back: the check above proves nothing")
}

// The link between two members of a call goes quiet for a couple of seconds. The member takes the
// lead and ends the streams of the coordinator it lost; then it hears the coordinator again, which
// still counts it in, and follows it. The stream was never ended: the member has it again.
func TestStreamSync_AMemberThatLedForAMomentGetsTheStreamBack(t *testing.T) {
	m, nodes, clocks := clockedRoom(t, 2)
	coord, viewer := nodes[0], nodes[1]
	var seq uint32
	startAndWatch(t, coord, viewer, "screen_1", &seq)

	// The coordinator keeps the member it does not hear, as it does for a little longer than the
	// member waits for it: its clock ahead, so that the test does not race its member timeout.
	clocks[0].advance(time.Hour)
	require.Eventually(t, func() bool {
		coord.cm.mu.RLock()
		defer coord.cm.mu.RUnlock()
		return coord.cm.activeRoom.memberSeen[viewer.id].After(time.Now().Add(30 * time.Minute))
	}, testutil.Slow(5*time.Second), 20*time.Millisecond, "no member heartbeat since the clock moved")

	m.mu.Lock()
	m.block = func(_, _ types.PeerID, _ transport.Kind) bool { return true }
	m.mu.Unlock()
	require.Eventually(t, func() bool {
		s, ok := viewer.cm.Snapshot()
		return ok && s.IsCoordinator
	}, testutil.Slow(8*time.Second), 10*time.Millisecond, "the member did not take the lead")
	m.mu.Lock()
	m.block = nil
	m.mu.Unlock()
	_, _, known := streamAt(viewer, "screen_1")
	require.False(t, known, "taking the lead did not end the stream: the test proves nothing")

	require.Eventually(t, func() bool {
		s, ok := viewer.cm.Snapshot()
		return ok && s.Coordinator == coord.id && s.Joined
	}, testutil.Slow(10*time.Second), 20*time.Millisecond, "the member did not go back to the coordinator")
	require.Eventually(t, func() bool {
		_, _, known := streamAt(viewer, "screen_1")
		return known
	}, testutil.Slow(12*time.Second), 20*time.Millisecond, "the stream never comes back to the member that led for a moment")
	require.NoError(t, viewer.cm.WatchStream("screen_1"))
	waitInStreamTree(t, viewer, "screen_1")
	keepsPlaying(t, coord, viewer, "screen_1", &seq)
}
