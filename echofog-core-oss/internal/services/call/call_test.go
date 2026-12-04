package call

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/internal/testutil"
	v2call "github.com/echofog/echofog-core/internal/v2/call"
	callpb "github.com/echofog/echofog-core/internal/v2/call/pb"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testSigner signs call signals with a real ed25519 identity, like the swarm does.
type testSigner struct {
	priv ed25519.PrivateKey
	pub  types.PeerPublicKey
}

func newTestSigner() *testSigner {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	s := &testSigner{priv: priv}
	copy(s.pub[:], pub)
	return s
}

func (s *testSigner) CreateSignature(data []byte) ([]byte, error) {
	return ed25519.Sign(s.priv, data), nil
}
func (s *testSigner) GetMyPubKey() types.PeerPublicKey { return s.pub }
func (s *testSigner) id() types.PeerID                 { return types.PeerPubKeyToID(s.pub) }

// mesh is an in-memory network: every frame is delivered asynchronously, nodes can be cut off.
type mesh struct {
	inflight atomic.Int64 // deliveries scheduled and not yet handled
	mu       sync.Mutex
	nodes    map[types.PeerID]*CallManager
	dead     map[types.PeerID]bool
	sent     atomic.Uint64
	drop     func(t transport.Kind, payload []byte) bool                   // simulated packet loss
	links    map[[2]types.PeerID]*shaper                                   // bottlenecks, by (from, to)
	tap      func(from, to types.PeerID, t transport.Kind, payload []byte) // sees every frame sent
	block    func(from, to types.PeerID, t transport.Kind) bool            // a link that swallows frames
	// dropTo loses a frame on one direction of one link, by what it carries: a test can lose one
	// signal without cutting the link.
	dropTo func(from, to types.PeerID, t transport.Kind, payload []byte) bool
}

func newMesh() *mesh {
	return &mesh{nodes: make(map[types.PeerID]*CallManager), dead: make(map[types.PeerID]bool), links: make(map[[2]types.PeerID]*shaper)}
}

// shaper is a bottleneck link, as a home router or a Wi-Fi hop is one: it sends kbps, and what
// has to wait queues up to queue long, past which it is dropped.
type shaper struct {
	mu      sync.Mutex
	kbps    float64
	queue   time.Duration
	free    time.Time // when the link has sent all it holds
	dropped atomic.Uint64
	passed  atomic.Uint64
}

// admit returns how long a packet takes to come out of the link, or false if it is dropped.
func (s *shaper) admit(size int, now time.Time) (time.Duration, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	start := now
	if s.free.After(now) {
		start = s.free
	}
	if start.Sub(now) > s.queue {
		s.dropped.Add(1)
		return 0, false
	}
	s.free = start.Add(time.Duration(float64(size*8) / s.kbps * float64(time.Millisecond)))
	s.passed.Add(1)
	return s.free.Sub(now), true
}

// shape puts a bottleneck on the link from one peer to another (nil kbps 0 removes it).
func (m *mesh) shape(from, to types.PeerID, kbps float64, queue time.Duration) *shaper {
	m.mu.Lock()
	defer m.mu.Unlock()
	if kbps <= 0 {
		delete(m.links, [2]types.PeerID{from, to})
		return nil
	}
	s := &shaper{kbps: kbps, queue: queue}
	m.links[[2]types.PeerID{from, to}] = s
	return s
}

type meshPort struct {
	m    *mesh
	self types.PeerID
}

func (p meshPort) SendRawFrame(to types.PeerID, t transport.Kind, payload []byte) error {
	return p.m.deliver(p.self, to, t, payload)
}

func (p meshPort) SendUnreliableFrame(to types.PeerID, t transport.Kind, payload []byte) error {
	return p.m.deliver(p.self, to, t, payload)
}

func (m *mesh) deliver(from, to types.PeerID, t transport.Kind, payload []byte) error {
	// counted before the cut is looked at: a frame that passed it just before a node was cut off is on its
	// way for whoever then waits for the mesh to fall quiet
	m.inflight.Add(1)
	scheduled := false
	defer func() {
		if !scheduled {
			m.inflight.Add(-1)
		}
	}()
	m.mu.Lock()
	target := m.nodes[to]
	cut := m.dead[from] || m.dead[to]
	drop := m.drop
	dropTo := m.dropTo
	link := m.links[[2]types.PeerID{from, to}]
	tap := m.tap
	if m.block != nil && m.block(from, to, t) {
		cut = true
	}
	m.mu.Unlock()
	if tap != nil {
		tap(from, to, t, payload)
	}
	if target == nil {
		return fmt.Errorf("peer %s not connected", to)
	}
	if cut || (drop != nil && drop(t, target.peekSignal(from, payload))) ||
		(dropTo != nil && dropTo(from, to, t, target.peekSignal(from, payload))) {
		return nil // a crashed peer or a lossy link silently swallows traffic
	}
	m.sent.Add(1)
	data := append([]byte(nil), payload...)
	wait := time.Duration(0)
	// The shapes model a media bottleneck. Call control is small and travels reliably: letting
	// a full media queue drop a heartbeat or a new media key would fail the room, not the link.
	media := t == transport.MediaAudio || t == transport.MediaVideo
	if link != nil && media {
		var ok bool
		if wait, ok = link.admit(len(payload), time.Now()); !ok {
			return nil
		}
	}
	scheduled = true
	time.AfterFunc(wait, func() {
		defer m.inflight.Add(-1)
		switch t {
		case transport.Signal, transport.SignalLossy:
			_ = target.handleIncomingSignaling(data, from)
		case transport.MediaAudio:
			_ = target.handleIncomingAudio(data, from)
		case transport.MediaVideo:
			_ = target.handleIncomingVideo(data, from)
		}
	})
	return nil
}

// peekSignal is a sealed signal as its receiver opens it, for tests that look at signals on the
// wire; anything else comes back as it is.
func (cm *CallManager) peekSignal(from types.PeerID, payload []byte) []byte {
	if !isSealedSignal(payload) {
		return payload
	}
	cm.mu.Lock()
	defer cm.mu.Unlock()
	if inner, err := cm.openSignalLocked(cm.activeRoom, from, payload); err == nil {
		return inner
	}
	return payload
}

func (m *mesh) kill(id types.PeerID) {
	m.mu.Lock()
	m.dead[id] = true
	m.mu.Unlock()
}

// mediaLog records delivered units per (kind, broadcaster, stream).
type mediaLog struct {
	mu    sync.Mutex
	units map[string]map[uint32]bool
	// raw keeps the payloads of the last audio units (whisper tests read what the room got).
	raw [][]byte
}

func (l *mediaLog) tap(p *media.MediaPacket) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if p.Kind == media.FrameAudio {
		l.raw = append(l.raw, append([]byte(nil), p.Payload...))
		if len(l.raw) > 400 {
			l.raw = l.raw[1:]
		}
	}
	k := fmt.Sprintf("%d/%s/%s", p.Kind, p.Broadcaster, p.StreamID)
	if l.units[k] == nil {
		l.units[k] = make(map[uint32]bool)
	}
	// payload carries the unit index so content corruption is caught, not only loss
	if len(p.Payload) >= 4 {
		l.units[k][binary.BigEndian.Uint32(p.Payload)] = true
	}
}

func (l *mediaLog) count(kind media.FrameKind, b types.PeerID, stream string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.units[fmt.Sprintf("%d/%s/%s", kind, b, stream)])
}

type testNode struct {
	cm  *CallManager
	id  types.PeerID
	log *mediaLog
}

func newRoom(t *testing.T, m *mesh, n int) ([]*testNode, []byte) {
	t.Helper()
	return newRoomWith(t, m, n, nil)
}

// holdTicks stops the room loops of nodes and waits until nothing is on its way through the mesh:
// from then on the nodes do only what the test makes them do. Call it after the room is made: the
// loops are let go again before the nodes leave.
func holdTicks(t *testing.T, m *mesh, nodes ...*testNode) {
	t.Helper()
	for _, nd := range nodes {
		gate := &nd.cm.tickGate
		gate.Lock()
		t.Cleanup(gate.Unlock)
	}
	require.Eventually(t, func() bool { return m.inflight.Load() == 0 }, testutil.Slow(10*time.Second), time.Millisecond, "the mesh did not fall quiet")
}

// newRoomWith is newRoom with a chance to set each manager up before it joins.
func newRoomWith(t *testing.T, m *mesh, n int, setup func(i int, cm *CallManager)) ([]*testNode, []byte) {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key)

	nodes := make([]*testNode, n)
	for i := range nodes {
		s := newTestSigner()
		cm := newCallManager(meshPort{m, s.id()}, s, s.id())
		log := &mediaLog{units: make(map[string]map[uint32]bool)}
		cm.OnMedia = log.tap
		if setup != nil {
			setup(i, cm)
		}
		nodes[i] = &testNode{cm: cm, id: s.id(), log: log}
		m.mu.Lock()
		m.nodes[s.id()] = cm
		m.mu.Unlock()
	}
	coord := nodes[0].id
	for i, nd := range nodes {
		prof := tree.PeerNodeProfile{UploadKbps: 40000, MaxRelayChildren: 2}
		if i%3 == 2 {
			prof = tree.PeerNodeProfile{UploadKbps: 3000, IsMobile: true}
		}
		require.NoError(t, nd.cm.JoinRoom("room-1", coord, key, prof))
	}
	t.Cleanup(func() {
		for _, nd := range nodes {
			_ = nd.cm.LeaveRoom()
		}
	})
	require.Eventually(t, func() bool { return roomConverged(nodes, nil) }, testutil.Slow(5*time.Second), 20*time.Millisecond, "room did not form")
	return nodes, key
}

// roomConverged: every live node joined and agrees on coordinator, epoch and membership.
func roomConverged(nodes []*testNode, dead map[types.PeerID]bool) bool {
	var ref *RoomSnapshot
	live := 0
	for _, nd := range nodes {
		if dead[nd.id] {
			continue
		}
		live++
		s, ok := nd.cm.Snapshot()
		if !ok || !s.Joined {
			return false
		}
		if ref == nil {
			ref = &s
			continue
		}
		if s.Coordinator != ref.Coordinator || s.Epoch != ref.Epoch || len(s.Members) != len(ref.Members) {
			return false
		}
	}
	return ref != nil && len(ref.Members) == live
}

// dumpRoom is evaluated lazily by fmt when a convergence assertion fails.
type roomDump struct {
	nodes []*testNode
	dead  map[types.PeerID]bool
}

func dumpRoom(nodes []*testNode, dead map[types.PeerID]bool) roomDump { return roomDump{nodes, dead} }

func (d roomDump) String() string {
	out := "\n"
	for i, nd := range d.nodes {
		s, ok := nd.cm.Snapshot()
		out += fmt.Sprintf("node %d %s dead=%v ok=%v coord=%s isCoord=%v epoch=%d joined=%v members=%d\n",
			i, nd.id.String()[:8], d.dead[nd.id], ok, s.Coordinator.String()[:8], s.IsCoordinator, s.Epoch, s.Joined, len(s.Members))
	}
	return out
}

func unit(i uint32, size int) []byte {
	b := make([]byte, size)
	binary.BigEndian.PutUint32(b, i)
	return b
}

// A manager takes the times of its events from its clock, so a test can pin them; the
// default is time.Now.
func TestRoom_JoinUsesTheManagerClock(t *testing.T) {
	m := newMesh()
	s := newTestSigner()
	cm := newCallManager(meshPort{m, s.id()}, s, s.id())
	fixed := time.Now().Add(-time.Minute)
	cm.now = func() time.Time { return fixed }
	require.NoError(t, cm.JoinRoom("room-1", s.id(), make([]byte, 32), tree.PeerNodeProfile{UploadKbps: 40000}))
	t.Cleanup(func() { _ = cm.LeaveRoom() })

	cm.mu.RLock()
	got := cm.activeRoom.startedAt
	cm.mu.RUnlock()
	assert.Equal(t, fixed, got)
}

func TestRoom_FormsAndAgreesOnTopology(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 7)

	s0, _ := nodes[0].cm.Snapshot()
	assert.True(t, s0.IsCoordinator)
	assert.Len(t, s0.Members, 7)
	for _, nd := range nodes[1:] {
		s, _ := nd.cm.Snapshot()
		assert.False(t, s.IsCoordinator)
		assert.Equal(t, nodes[0].id, s.Coordinator)
	}
}

func TestRoom_TwoStreamsReachEveryViewer(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 8)
	a, b := nodes[1], nodes[4] // two broadcasters, neither is the coordinator

	q1080, _ := tree.QualityByID("1080p60")
	q720, _ := tree.QualityByID("720p30")
	require.NoError(t, a.cm.StartStream("a-screen", "screen", q1080))
	require.NoError(t, b.cm.StartStream("b-cam", "camera", q720))

	for _, nd := range nodes {
		if nd != a {
			require.NoError(t, nd.cm.WatchStream("a-screen"))
		}
		if nd != b {
			require.NoError(t, nd.cm.WatchStream("b-cam"))
		}
	}
	// wait until every replica of both trees covers all 7 viewers
	require.Eventually(t, func() bool {
		for _, nd := range nodes {
			for _, s := range []string{"a-screen", "b-cam"} {
				sm, ok := nd.cm.StreamTree(s)
				if !ok || len(sm.ParentMap) != 7 {
					return false
				}
			}
		}
		return true
	}, 5*time.Second, 20*time.Millisecond)

	// All replicas must be identical: that is what makes relaying consistent.
	ref, _ := nodes[0].cm.StreamTree("a-screen")
	for _, nd := range nodes[1:] {
		sm, _ := nd.cm.StreamTree("a-screen")
		assert.Equal(t, ref.ParentMap, sm.ParentMap)
		assert.Equal(t, ref.Epoch, sm.Epoch)
	}

	// paced like real media (a frame every few milliseconds), not all at once: an unpaced burst
	// overflows relay queues, and a unit lost at the very end of a stream has no later unit to
	// reveal the gap, so nothing could ever recover it
	const units = 300
	for i := uint32(0); i < units; i++ {
		require.NoError(t, a.cm.PublishVideo("a-screen", unit(i, 2400))) // 2 fragments each
		require.NoError(t, b.cm.PublishVideo("b-cam", unit(i, 900)))
		if i%10 == 0 {
			require.NoError(t, nodes[2].cm.PublishAudio(unit(i/10, 160)))
			time.Sleep(5 * time.Millisecond)
		}
	}

	require.Eventually(t, func() bool {
		for _, nd := range nodes {
			if nd != a && nd.log.count(media.FrameVideo, a.id, "a-screen") < units {
				return false
			}
			if nd != b && nd.log.count(media.FrameVideo, b.id, "b-cam") < units {
				return false
			}
			if nd != nodes[2] && nd.log.count(media.FrameAudio, nodes[2].id, "voice") < units/10 {
				return false
			}
		}
		return true
	}, 10*time.Second, 20*time.Millisecond)

	for _, nd := range nodes {
		st := nd.cm.MediaStats()
		assert.Zero(t, st.DecryptFailures)
		assert.Zero(t, st.Malformed)
	}
	assert.Equal(t, a.id, nodes[3].cm.activeRoom.announces["a-screen"].Broadcaster)
}

func TestRoom_RelayCrashRehomesViewers(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 8)
	b := nodes[1]
	b.cm.SetUploadCapacity(5000) // can feed only two 720p viewers itself: the rest must be relayed
	q, _ := tree.QualityByID("720p30")
	require.NoError(t, b.cm.StartStream("s", "screen", q))
	for _, nd := range nodes {
		if nd != b {
			require.NoError(t, nd.cm.WatchStream("s"))
		}
	}
	require.Eventually(t, func() bool {
		sm, ok := nodes[0].cm.StreamTree("s")
		return ok && len(sm.ParentMap) == 7
	}, 5*time.Second, 20*time.Millisecond)
	sm0, _ := nodes[0].cm.StreamTree("s")
	assert.LessOrEqual(t, len(sm0.DistributionTree[b.id]), 2)

	// Crash a viewer that relays to others.
	sm, _ := nodes[0].cm.StreamTree("s")
	var relay *testNode
	for _, nd := range nodes {
		if nd != b && len(sm.DistributionTree[nd.id]) > 0 && nd != nodes[0] {
			relay = nd
		}
	}
	require.NotNil(t, relay, "tree should use a viewer as relay")
	m.kill(relay.id)
	dead := map[types.PeerID]bool{relay.id: true}

	if !assert.Eventually(t, func() bool { return roomConverged(nodes, dead) }, 6*time.Second, 50*time.Millisecond) {
		t.Fatal(dumpRoom(nodes, dead).String())
	}
	require.Eventually(t, func() bool {
		for _, nd := range nodes {
			if dead[nd.id] {
				continue
			}
			sm, ok := nd.cm.StreamTree("s")
			if !ok || len(sm.ParentMap) != 6 {
				return false
			}
		}
		return true
	}, 5*time.Second, 20*time.Millisecond)

	for i := uint32(0); i < 100; i++ {
		require.NoError(t, b.cm.PublishVideo("s", unit(i, 1200)))
	}
	require.Eventually(t, func() bool {
		for _, nd := range nodes {
			if nd != b && !dead[nd.id] && nd.log.count(media.FrameVideo, b.id, "s") < 100 {
				return false
			}
		}
		return true
	}, 5*time.Second, 20*time.Millisecond)
}

func TestRoom_CoordinatorCrashElectsAndStreamsSurvive(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 7)
	var changed atomic.Int32
	for _, nd := range nodes[1:] {
		nd.cm.OnCoordinatorChanged = func(types.PeerID, uint64) { changed.Add(1) }
	}

	b := nodes[2]
	q, _ := tree.QualityByID("720p30")
	require.NoError(t, b.cm.StartStream("s", "screen", q))
	for _, nd := range nodes[1:] {
		if nd != b {
			require.NoError(t, nd.cm.WatchStream("s"))
		}
	}
	require.Eventually(t, func() bool {
		sm, ok := nodes[1].cm.StreamTree("s")
		return ok && len(sm.ParentMap) == 5
	}, 5*time.Second, 20*time.Millisecond)

	old := nodes[0].id
	m.kill(old)
	dead := map[types.PeerID]bool{old: true}
	require.Eventually(t, func() bool { return roomConverged(nodes, dead) }, 10*time.Second, 50*time.Millisecond, "no new coordinator")

	s, _ := nodes[1].cm.Snapshot()
	assert.NotEqual(t, old, s.Coordinator)
	assert.Len(t, s.Members, 6)
	coordinators := 0
	for _, nd := range nodes[1:] {
		if sn, _ := nd.cm.Snapshot(); sn.IsCoordinator {
			coordinators++
		}
	}
	assert.Equal(t, 1, coordinators, "exactly one coordinator after failover")
	assert.Positive(t, changed.Load())

	require.Eventually(t, func() bool {
		for _, nd := range nodes[1:] {
			sm, ok := nd.cm.StreamTree("s")
			if !ok || len(sm.ParentMap) != 5 {
				return false
			}
		}
		return true
	}, 5*time.Second, 20*time.Millisecond, "stream lost in failover")

	for i := uint32(0); i < 50; i++ {
		require.NoError(t, b.cm.PublishVideo("s", unit(i, 700)))
	}
	require.Eventually(t, func() bool {
		for _, nd := range nodes[1:] {
			if nd != b && nd.log.count(media.FrameVideo, b.id, "s") < 50 {
				return false
			}
		}
		return true
	}, 5*time.Second, 20*time.Millisecond)
}

func TestRoom_KeyframeRequestReachesBroadcaster(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 6)
	b := nodes[3]
	var served atomic.Int32
	b.cm.OnKeyframeRequest = func(string) { served.Add(1) }

	q, _ := tree.QualityByID("720p30")
	require.NoError(t, b.cm.StartStream("s", "screen", q))
	b.cm.SetRewindEnabled("s", false) // this test is about the keyframe requests of viewers: no periodic ones for a buffer
	// joining viewers ask for a keyframe as soon as they are attached
	for _, nd := range nodes {
		if nd != b {
			require.NoError(t, nd.cm.WatchStream("s"))
		}
	}
	require.Eventually(t, func() bool { return served.Load() > 0 }, 5*time.Second, 20*time.Millisecond)

	// a gap in the stream triggers another request after the rate limit window, once the viewers
	// stopped waiting for the keyframe they asked for on joining (these units are not H.264). Under
	// load some viewers attach and ask later than others: wait until the last of them is past both
	// windows, which is when no new request was served for one of them.
	var before int32
	for i := 0; i < 5; i++ {
		before = served.Load()
		time.Sleep(max(keyframeServeInterval, media.KeyframePending) + 50*time.Millisecond)
		if served.Load() == before {
			break
		}
	}
	m.mu.Lock()
	m.drop = func(t transport.Kind, payload []byte) bool {
		p, err := media.Decode(payload)
		// with its parity too, or FEC rebuilds it
		return t == transport.MediaVideo && err == nil && (p.Seq == 2 || p.Kind == media.FrameVideoFEC)
	}
	m.mu.Unlock()
	require.NoError(t, b.cm.PublishVideo("s", unit(0, 100))) // seq 1
	require.Eventually(t, func() bool {
		for _, nd := range nodes {
			if nd != b && nd.log.count(media.FrameVideo, b.id, "s") < 1 {
				return false
			}
		}
		return true
	}, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, b.cm.PublishVideo("s", unit(1, 100))) // seq 2, lost on every link
	require.NoError(t, b.cm.PublishVideo("s", unit(2, 100))) // seq 3 reveals the gap
	require.Eventually(t, func() bool { return served.Load() > before }, 5*time.Second, 20*time.Millisecond)
	assert.Positive(t, b.cm.KeyframesServed())
}

// One fragment lost on one tree link is resent by the parent after a NACK: every viewer gets
// every unit and nobody asks the broadcaster for a keyframe.
func TestRoom_LostFragmentRecoveredByNack(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 6)
	b := nodes[3]
	q, _ := tree.QualityByID("720p30")
	require.NoError(t, b.cm.StartStream("s", "screen", q))
	for _, nd := range nodes {
		if nd != b {
			require.NoError(t, nd.cm.WatchStream("s"))
		}
	}
	allGot := func(n int) func() bool {
		return func() bool {
			for _, nd := range nodes {
				if nd != b && nd.log.count(media.FrameVideo, b.id, "s") < n {
					return false
				}
			}
			return true
		}
	}
	// every node holds the full distribution tree before anything is sent
	require.Eventually(t, func() bool {
		for _, nd := range nodes {
			sm, ok := nd.cm.StreamTree("s")
			if !ok || len(sm.ParentMap) != len(nodes)-1 {
				return false
			}
		}
		return true
	}, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, b.cm.PublishVideo("s", unit(0, 1500))) // seq 1
	require.Eventually(t, allGot(1), 5*time.Second, 20*time.Millisecond)
	time.Sleep(keyframeMinInterval) // let the join-time keyframe requests settle

	var dropped atomic.Bool
	var keyframeRequests, nackSignals atomic.Int32
	m.mu.Lock()
	m.drop = func(t transport.Kind, payload []byte) bool {
		switch t {
		case transport.Signal:
			if env, err := signaling.DecodeSignal(payload); err == nil {
				switch env.Action {
				case signaling.ActionKeyframeRequest:
					keyframeRequests.Add(1)
				case signaling.ActionNack:
					nackSignals.Add(1)
				}
			}
		case transport.MediaVideo:
			p, err := media.Decode(payload)
			// the first copy of fragment 1 of seq 2 is lost, on whichever link carries it first
			return err == nil && p.Seq == 2 && p.FragIdx == 1 && dropped.CompareAndSwap(false, true)
		}
		return false
	}
	m.mu.Unlock()

	require.NoError(t, b.cm.PublishVideo("s", unit(1, 1500))) // seq 2, two fragments
	require.NoError(t, b.cm.PublishVideo("s", unit(2, 1500))) // seq 3 reveals the gap
	require.Eventually(t, allGot(3), 5*time.Second, 20*time.Millisecond)
	require.True(t, dropped.Load())

	time.Sleep(300 * time.Millisecond) // past the 200 ms reorder window that would ask for a keyframe
	assert.Positive(t, nackSignals.Load())
	assert.Zero(t, keyframeRequests.Load(), "the NACK recovered the unit, no keyframe needed")
	var retransmitted uint64
	for _, nd := range nodes {
		retransmitted += nd.cm.MediaStats().Retransmitted
	}
	assert.Positive(t, retransmitted)
}

func TestRoom_RejectsForgedAndUnauthorizedSignals(t *testing.T) {
	m := newMesh()
	nodes, key := newRoom(t, m, 4)
	coord, victim, attacker := nodes[0], nodes[1], nodes[2]

	// 1. A member forging a tree manifest in the coordinator's name: signature check fails.
	forged := tree.BuildVoiceTopology("room-1", 999, coord.id, nil)
	env := signaling.CallSignalEnvelope{
		Action: signaling.ActionTreeManifest, CallID: "room-1", Sender: coord.id,
		SenderPubKey: newTestSigner().pub, Epoch: 999,
	}
	env.Payload, _ = json.Marshal(forged)
	raw, _ := json.Marshal(env)
	assert.Error(t, victim.cm.handleIncomingSignaling(raw, attacker.id))
	s, _ := victim.cm.Snapshot()
	assert.NotEqual(t, uint64(999), s.Epoch)

	// 2. A correctly signed unicast relayed by someone else is a spoof.
	signer := newTestSigner()
	raw, _ = signaling.EncodeSignedSignal(signer, signaling.ActionStreamSubscribe, "room-1", signer.id(), 1, nil)
	assert.ErrorIs(t, coord.cm.handleIncomingSignaling(raw, attacker.id), ErrSpoofedSender)

	// 3. An outsider with a valid identity but no room key cannot join.
	outsider := newTestSigner()
	ocm := newCallManager(meshPort{m, outsider.id()}, outsider, outsider.id())
	m.mu.Lock()
	m.nodes[outsider.id()] = ocm
	m.mu.Unlock()
	wrongKey := make([]byte, 32)
	require.NoError(t, ocm.JoinRoom("room-1", coord.id, wrongKey, tree.PeerNodeProfile{UploadKbps: 1000}))
	defer ocm.LeaveRoom()
	time.Sleep(1500 * time.Millisecond)
	s, _ = coord.cm.Snapshot()
	assert.Len(t, s.Members, 4, "outsider must not be admitted")

	// 4. A member cannot announce someone else's election.
	raw, _ = signaling.EncodeSignedSignal(attacker.cm.signer, signaling.ActionCoordinatorElection, "room-1", attacker.id, 1000, victim.id)
	require.NoError(t, victim.cm.handleIncomingSignaling(raw, attacker.id))
	s, _ = victim.cm.Snapshot()
	assert.Equal(t, coord.id, s.Coordinator)

	// 5. Someone outside the call who knows its ID announces their own election, with a far
	// higher epoch, and a heartbeat and a manifest as its coordinator: a valid signature, but not a
	// participant, so the call does not follow.
	stranger := newTestSigner()
	raw, _ = signaling.EncodeSignedSignal(stranger, signaling.ActionCoordinatorElection, "room-1", stranger.id(), 5000, stranger.id())
	require.NoError(t, victim.cm.handleIncomingSignaling(raw, attacker.id))
	raw, _ = signaling.EncodeSignedSignal(stranger, signaling.ActionCoordinatorHeartbeat, "room-1", stranger.id(), 5001, signaling.CoordinatorHeartbeatPayload{})
	require.NoError(t, victim.cm.handleIncomingSignaling(raw, attacker.id))
	hijack := tree.BuildVoiceTopology("room-1", 5002, stranger.id(), nil)
	raw, _ = signaling.EncodeSignedSignal(stranger, signaling.ActionTreeManifest, "room-1", stranger.id(), 5002, hijack)
	require.NoError(t, victim.cm.handleIncomingSignaling(raw, attacker.id))
	s, _ = victim.cm.Snapshot()
	assert.Equal(t, coord.id, s.Coordinator, "an outsider cannot take the call over")
	assert.Less(t, s.Epoch, uint64(5000))
	_ = key
}

func TestCallManager_EdgeCases(t *testing.T) {
	var id types.PeerID
	id[0] = 0x99
	cm := newCallManager(nil, nil, id)

	assert.ErrorIs(t, cm.StartScreenShare("stream1", "screen", 1000), ErrNotInCall)
	assert.ErrorIs(t, cm.StopScreenShare("stream1"), ErrNotInCall)
	assert.ErrorIs(t, cm.WatchStream("stream1"), ErrNotInCall)
	assert.ErrorIs(t, cm.UnwatchStream("stream1"), ErrNotInCall)
	assert.ErrorIs(t, cm.PublishAudio([]byte{1}), ErrNotInCall)

	assert.ErrorIs(t, cm.JoinRoom("r1", id, nil, tree.PeerNodeProfile{}), ErrInvalidRoomKey)
	key := make([]byte, 32)
	require.NoError(t, cm.JoinRoom("r1", id, key, tree.PeerNodeProfile{UploadKbps: 6000}))
	assert.ErrorIs(t, cm.JoinRoom("r1", id, key, tree.PeerNodeProfile{}), ErrCallAlreadyActive)

	q4k, _ := tree.QualityByID("2160p60")
	assert.ErrorIs(t, cm.StartStream("s", "screen", q4k), tree.ErrInsufficientUpload)
	assert.Error(t, cm.StartStream("voice", "screen", tree.CustomQuality(100)), "reserved id")
	assert.ErrorIs(t, cm.PublishVideo("not-mine", []byte{1}), ErrNoLocalStream)
	assert.ErrorIs(t, cm.UpdateStreamQuality("not-mine", q4k), ErrNoLocalStream)
	assert.Equal(t, "720p60", tree.BestQualityFor(6000).ID)

	assert.Equal(t, "CallManager", cm.Name())
	require.NoError(t, cm.Stop())
	_, ok := cm.Snapshot()
	assert.False(t, ok)
}

func TestDeriveRoom(t *testing.T) {
	inv := NewInviteSecret()
	assert.Len(t, inv, len("call_")+64)
	id1, k1 := DeriveRoom(inv)
	id2, k2 := DeriveRoom(inv)
	assert.Equal(t, id1, id2)
	assert.Equal(t, k1, k2)
	assert.Len(t, k1, 32)
	assert.NotContains(t, id1, inv[5:15], "room id must not leak the secret")
	_, k3 := DeriveRoom(NewInviteSecret())
	assert.False(t, bytes.Equal(k1, k3))
}

func TestRoom_RelayCrashHealsWithinASecond(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 8)
	b := nodes[1]
	b.cm.SetUploadCapacity(5000)
	q, _ := tree.QualityByID("720p30")
	require.NoError(t, b.cm.StartStream("s", "screen", q))
	for _, nd := range nodes {
		if nd != b {
			require.NoError(t, nd.cm.WatchStream("s"))
		}
	}
	require.Eventually(t, func() bool {
		sm, ok := nodes[0].cm.StreamTree("s")
		return ok && len(sm.ParentMap) == 7
	}, 5*time.Second, 20*time.Millisecond)
	time.Sleep(500 * time.Millisecond) // links exchange pulses, nobody is in the grace period

	sm, _ := nodes[0].cm.StreamTree("s")
	var relay *testNode
	var orphans []types.PeerID
	for _, nd := range nodes {
		if nd != b && nd != nodes[0] && len(sm.DistributionTree[nd.id]) > 0 {
			relay, orphans = nd, sm.DistributionTree[nd.id]
			break
		}
	}
	require.NotNil(t, relay)
	m.kill(relay.id)
	crash := time.Now()

	// Orphans must be re-homed long before the 2.5 s member timeout would remove the relay.
	require.Eventually(t, func() bool {
		cur, ok := nodes[0].cm.StreamTree("s")
		if !ok {
			return false
		}
		for _, o := range orphans {
			if p, attached := cur.ParentMap[o]; !attached || p == relay.id {
				return false
			}
		}
		return true
	}, 2*time.Second, 10*time.Millisecond)
	healed := time.Since(crash)
	t.Logf("orphans re-homed %v after the relay crashed", healed)
	assert.Less(t, healed, 1500*time.Millisecond)
}

func TestRoom_UserCanSwitchRelay(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 7)
	b := nodes[1]
	b.cm.SetUploadCapacity(3000) // one direct viewer: everybody else is relayed
	q, _ := tree.QualityByID("720p30")
	require.NoError(t, b.cm.StartStream("s", "screen", q))
	for _, nd := range nodes {
		if nd != b {
			require.NoError(t, nd.cm.WatchStream("s"))
		}
	}
	require.Eventually(t, func() bool {
		sm, ok := nodes[0].cm.StreamTree("s")
		return ok && len(sm.ParentMap) == 6
	}, 5*time.Second, 20*time.Millisecond)

	sm, _ := nodes[0].cm.StreamTree("s")
	var viewer *testNode
	for _, nd := range nodes {
		if p, ok := sm.ParentMap[nd.id]; ok && p != b.id {
			viewer = nd
			break
		}
	}
	require.NotNil(t, viewer)
	old := sm.ParentMap[viewer.id]
	require.NoError(t, viewer.cm.RequestRelayChange("s"))
	require.Eventually(t, func() bool {
		cur, _ := viewer.cm.StreamTree("s")
		return cur != nil && cur.ParentMap[viewer.id] != old && containsID(cur.Avoid[viewer.id], old)
	}, 5*time.Second, 20*time.Millisecond)
	assert.ErrorIs(t, b.cm.RequestRelayChange("s"), ErrNotWatching, "the broadcaster has no relay")
}

func containsID(list []types.PeerID, p types.PeerID) bool {
	for _, x := range list {
		if x == p {
			return true
		}
	}
	return false
}

func TestRoom_SpamReportsKickAndBan(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 6)
	spammer := nodes[4]
	var kicked atomic.Value
	spammer.cm.OnKicked = func(reason string) { kicked.Store(reason) }

	assert.ErrorIs(t, nodes[1].cm.ReportMember(nodes[1].id, "x"), ErrSelfReport)

	// one report is not enough
	require.NoError(t, nodes[1].cm.ReportMember(spammer.id, "garbage video"))
	time.Sleep(300 * time.Millisecond)
	s, _ := nodes[0].cm.Snapshot()
	assert.Len(t, s.Members, 6)

	// reports from two distinct members (a third of five others, at least two) remove it
	require.NoError(t, nodes[2].cm.ReportMember(spammer.id, "garbage video"))
	require.Eventually(t, func() bool {
		s, _ := nodes[0].cm.Snapshot()
		return len(s.Members) == 5 && kicked.Load() != nil
	}, 5*time.Second, 20*time.Millisecond)
	_, inCall := spammer.cm.Snapshot()
	require.Eventually(t, func() bool { _, in := spammer.cm.Snapshot(); return !in }, 2*time.Second, 20*time.Millisecond)
	_ = inCall

	// the ban holds: rejoining with the right key is refused
	key := nodes[0].cm.activeRoom.RoomKey
	require.NoError(t, spammer.cm.JoinRoom("room-1", nodes[0].id, key, tree.PeerNodeProfile{UploadKbps: 1000}))
	time.Sleep(1500 * time.Millisecond)
	s, _ = nodes[0].cm.Snapshot()
	assert.Len(t, s.Members, 5)
}

// The sound of a shared screen reaches the people watching it, relayed down the stream's tree,
// and nobody else.
func TestRoom_ScreenSoundReachesOnlyViewers(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 6)
	a := nodes[1]
	q, _ := tree.QualityByID("720p30")
	require.NoError(t, a.cm.StartStream("a-screen", "screen", q))
	viewers := nodes[2:5] // nodes[0] and nodes[5] do not watch
	for _, nd := range viewers {
		require.NoError(t, nd.cm.WatchStream("a-screen"))
	}
	require.Eventually(t, func() bool {
		for _, nd := range nodes {
			sm, ok := nd.cm.StreamTree("a-screen")
			if !ok || len(sm.ParentMap) != len(viewers) {
				return false
			}
		}
		return true
	}, 5*time.Second, 20*time.Millisecond)

	const units = 50
	for i := uint32(0); i < units; i++ {
		require.NoError(t, a.cm.PublishStreamAudio("a-screen", unit(i, 300)))
		time.Sleep(2 * time.Millisecond)
	}
	assert.ErrorIs(t, nodes[2].cm.PublishStreamAudio("a-screen", unit(0, 10)), ErrNoLocalStream, "only the broadcaster sends a stream's sound")

	require.Eventually(t, func() bool {
		for _, nd := range viewers {
			if nd.log.count(media.FrameStreamAudio, a.id, "a-screen") < units {
				return false
			}
		}
		return true
	}, 5*time.Second, 20*time.Millisecond)
	for _, nd := range []*testNode{nodes[0], nodes[5]} {
		assert.Zero(t, nd.log.count(media.FrameStreamAudio, a.id, "a-screen"), "not watching: no sound")
	}
	for _, nd := range nodes {
		assert.Zero(t, nd.cm.MediaStats().Malformed)
	}
}

// parentLostCounter counts ParentLost signals sent by one node, keyed by the reported parent.
func parentLostCounter(m *mesh, from types.PeerID) func() map[types.PeerID]int {
	var mu sync.Mutex
	got := make(map[types.PeerID]int)
	m.mu.Lock()
	m.drop = func(t transport.Kind, payload []byte) bool {
		var env signaling.CallSignalEnvelope
		if t != transport.Signal || json.Unmarshal(payload, &env) != nil ||
			env.Action != signaling.ActionParentLost || env.Sender != from {
			return false
		}
		var parent types.PeerID
		_ = json.Unmarshal(env.Payload, &parent)
		mu.Lock()
		got[parent]++
		mu.Unlock()
		return false
	}
	m.mu.Unlock()
	return func() map[types.PeerID]int {
		mu.Lock()
		defer mu.Unlock()
		out := make(map[types.PeerID]int, len(got))
		for k, v := range got {
			out[k] = v
		}
		return out
	}
}

// silentParentTicks runs 15 member ticks (1.4 s) of a node whose voice parent went quiet 900 ms
// ago, with the given standby. The room lock is held throughout, so real pulses cannot interfere.
func silentParentTicks(nd *testNode, standby types.PeerID) (primary types.PeerID) {
	nd.cm.mu.Lock()
	defer nd.cm.unlockAndFlush()
	room := nd.cm.activeRoom
	manifest := *room.VoiceManifest
	manifest.ParentMap = make(map[types.PeerID]tree.ParentAssignment, len(room.VoiceManifest.ParentMap))
	for k, v := range room.VoiceManifest.ParentMap {
		manifest.ParentMap[k] = v
	}
	ass := manifest.ParentMap[nd.id]
	ass.StandbyParent = standby
	manifest.ParentMap[nd.id] = ass
	room.VoiceManifest = &manifest

	t0 := time.Now()
	room.LastTreePulse = t0.Add(-900 * time.Millisecond)
	for k := 0; k < 15; k++ {
		nd.cm.memberTickLocked(room, t0.Add(time.Duration(k)*tickInterval))
	}
	return ass.PrimaryParent
}

func TestRoom_SilentParentWithoutStandbyIsReportedOncePerSecond(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 4)
	victim := nodes[1]
	sent := parentLostCounter(m, victim.id)

	primary := silentParentTicks(victim, types.PeerID{})
	time.Sleep(300 * time.Millisecond) // the outbox delivers asynchronously

	// t0 and t0+1s: two reports, not one per 100 ms tick
	assert.Equal(t, map[types.PeerID]int{primary: 2}, sent())
}

func TestRoom_SilentStandbyParentIsReportedToo(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 4)
	victim := nodes[1]
	snap, _ := victim.cm.Snapshot()
	var standby types.PeerID
	victim.cm.mu.RLock()
	primaryNow := victim.cm.activeRoom.VoiceManifest.ParentMap[victim.id].PrimaryParent
	victim.cm.mu.RUnlock()
	for _, p := range snap.Members {
		if p != victim.id && p != primaryNow {
			standby = p
			break
		}
	}
	require.NotEqual(t, types.PeerID{}, standby)
	sent := parentLostCounter(m, victim.id)

	primary := silentParentTicks(victim, standby)
	time.Sleep(300 * time.Millisecond)

	// t0: fail over and report the primary; t0+1s: the standby is silent too, report both
	assert.Equal(t, map[types.PeerID]int{primary: 2, standby: 1}, sent())
	victim.cm.mu.RLock()
	assert.True(t, victim.cm.activeRoom.usingStandby)
	victim.cm.mu.RUnlock()
}

// A "feeder silent" report naming the coordinator (stale, from a member that was cut off) must
// not make the coordinator remove itself from its own room.
func TestRoom_StaleReportAboutCoordinatorIsIgnored(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 3)
	coord := nodes[0]

	coord.cm.mu.Lock()
	room := coord.cm.activeRoom
	coord.cm.reparentLocked(room, nodes[1].id, signaling.ReparentPayload{StreamID: "s", Avoid: coord.id, Reason: "silent"}, time.Now())
	_, reported := room.reportedLost[coord.id]
	for k := 1; k <= 30; k++ {
		coord.cm.coordinatorTickLocked(room, time.Now().Add(time.Duration(k)*tickInterval))
	}
	_, still := room.ConnectedPeers[coord.id]
	coord.cm.mu.Unlock()

	assert.False(t, reported, "a report about the coordinator itself is not recorded")
	assert.True(t, still, "the coordinator stays in its own room")
}

// A node that led the call and then joined the half that kept going is no longer the coordinator.
// A member of its old half that still probes it must not take its answer as proof of life, or it
// never notices the new coordinator and stays behind alone at the old epoch.
func TestRoom_AFormerCoordinatorDoesNotAnswerForTheCoordinator(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	wasCoord, member := nodes[0], nodes[1]

	wasCoord.cm.mu.Lock()
	wasCoord.cm.activeRoom.Coordinator = member.id
	wasCoord.cm.activeRoom.IsCoordinator = false
	wasCoord.cm.mu.Unlock()

	var pongs atomic.Int32
	m.mu.Lock()
	m.tap = func(from, to types.PeerID, _ transport.Kind, payload []byte) {
		if from != wasCoord.id || to != member.id {
			return
		}
		env, err := signaling.DecodeSignal(member.cm.peekSignal(from, payload))
		if err == nil && env.Action == signaling.ActionPong {
			pongs.Add(1)
		}
	}
	m.mu.Unlock()

	raw, err := signaling.EncodeSignedSignal(member.cm.signer, signaling.ActionPing, "room-1", member.id, 1, nil)
	require.NoError(t, err)
	require.NoError(t, wasCoord.cm.handleIncomingSignaling(raw, member.id))
	time.Sleep(200 * time.Millisecond) // the pong, if any, travels asynchronously
	assert.Zero(t, pongs.Load(), "a node that no longer leads does not answer for the coordinator")
}

// A coordinator left alone by a cut line has counted down its members on its own, so its epoch is
// higher than that of the room that kept going. When it asks that room to take it back, the room's
// sync must bring it in even at the older epoch: the lone half yields, the half with the members
// keeps the call.
func TestRoom_LoneCoordinatorTakesTheRoomThatKeptGoing(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 3)
	kept, cut := nodes[0], nodes[1]

	// the cut-off node as it comes back: alone, leading its own half at a higher epoch
	cut.cm.mu.Lock()
	room := cut.cm.activeRoom
	room.Coordinator, room.IsCoordinator = cut.id, true
	room.formerCoordinator = kept.id
	room.joined = true
	room.Epoch = 40
	room.ConnectedPeers = map[types.PeerID]tree.PeerNodeProfile{cut.id: room.MyProfile}
	cut.cm.mu.Unlock()

	kept.cm.mu.Lock()
	sync := signaling.RoomSyncPayload{Voice: kept.cm.activeRoom.VoiceManifest, Streams: kept.cm.activeRoom.StreamEngine.Snapshot()}
	raw, err := kept.cm.encodeLocked(kept.cm.activeRoom, signaling.ActionRoomSync, sync)
	kept.cm.mu.Unlock()
	require.NoError(t, err)
	require.Greater(t, len(sync.Voice.Profiles), 1, "the kept room has the other members")

	require.NoError(t, cut.cm.handleIncomingSignaling(raw, kept.id))
	s, ok := cut.cm.Snapshot()
	require.True(t, ok)
	assert.Equal(t, kept.id, s.Coordinator, "the lone half joins the room that kept going")
	assert.False(t, s.IsCoordinator)
	assert.Equal(t, sync.Voice.Epoch, s.Epoch)
	assert.True(t, s.Joined)
}

// A member cut off for longer than the timeouts takes over; once its line is back the two halves
// become one room again.
func TestRoom_CutOffMemberRejoinsAfterItsLineComesBack(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 3)
	cut := nodes[1]

	m.kill(cut.id)
	require.Eventually(t, func() bool {
		s, ok := cut.cm.Snapshot()
		return ok && s.IsCoordinator
	}, testutil.Slow(6*time.Second), 50*time.Millisecond, "the cut-off member takes over alone")
	require.Eventually(t, func() bool {
		s, _ := nodes[0].cm.Snapshot()
		return len(s.Members) == 2
	}, testutil.Slow(6*time.Second), 50*time.Millisecond, "the coordinator drops it")

	m.mu.Lock()
	delete(m.dead, cut.id)
	m.mu.Unlock()
	require.Eventually(t, func() bool { return roomConverged(nodes, nil) }, testutil.Slow(6*time.Second), 50*time.Millisecond,
		"one room again: %v", dumpRoom(nodes, nil))
}

// Each member's tile backdrop reaches everybody without anyone moving in the voice tree, a member
// joining later learns the ones chosen before it came, and a malformed name is the plain look.
func TestRoom_BackdropsReachEveryMember(t *testing.T) {
	m := newMesh()
	nodes, key := newRoom(t, m, 5)
	before, _ := nodes[1].cm.Snapshot()

	for _, b := range []string{"a", "b", "c", "matrix"} {
		nodes[2].cm.SetBackdrop(b) // changed faster than the manifest goes out: the last one wins
	}
	nodes[0].cm.SetBackdrop("waves") // the coordinator's own
	nodes[3].cm.SetBackdrop("Not A Name!")
	backdropsAre := func(list []*testNode, want map[types.PeerID]string) func() bool {
		return func() bool {
			for _, nd := range list {
				if s, _ := nd.cm.Snapshot(); !assert.ObjectsAreEqual(want, s.Backdrops) {
					return false
				}
			}
			return true
		}
	}
	want := map[types.PeerID]string{nodes[0].id: "waves", nodes[2].id: "matrix"}
	require.Eventually(t, backdropsAre(nodes, want), 5*time.Second, 20*time.Millisecond)
	after, _ := nodes[1].cm.Snapshot()
	assert.Equal(t, before.Epoch, after.Epoch, "a new look does not rebuild the tree")

	s := newTestSigner()
	late := &testNode{cm: newCallManager(meshPort{m, s.id()}, s, s.id()), id: s.id()}
	m.mu.Lock()
	m.nodes[late.id] = late.cm
	m.mu.Unlock()
	t.Cleanup(func() { _ = late.cm.LeaveRoom() })
	require.NoError(t, late.cm.JoinRoom("room-1", nodes[0].id, key, tree.PeerNodeProfile{UploadKbps: 40000, MaxRelayChildren: 2, Backdrop: "cubes"}))
	all := append(nodes, late)
	want[late.id] = "cubes"
	require.Eventually(t, backdropsAre(all, want), 5*time.Second, 20*time.Millisecond)

	nodes[2].cm.SetBackdrop("")
	delete(want, nodes[2].id)
	require.Eventually(t, backdropsAre(all, want), 5*time.Second, 20*time.Millisecond)
}

// Every JOIN attempt, the first and a rejoin in the same room, carries its own fresh 16-byte
// join_salt: the v2 call/2 mapping refuses a join without it (ValidateJoin), and the guard admits
// the new pair while the old one is a replay (services.md 9.1-9.2).
func TestARejoinInTheSameRoomCarriesAFreshJoinSalt(t *testing.T) {
	id := types.PeerID{7}
	cm := newCallManager(nil, nil, id)
	key := make([]byte, 32)
	require.NoError(t, cm.JoinRoom("r1", id, key, tree.PeerNodeProfile{UploadKbps: 6000}))

	cm.mu.Lock()
	room := cm.activeRoom
	cm.sendJoinLocked(room, cm.now()) // a member enters by sending a JOIN; the salt is born here
	first := cm.joinPayloadLocked(room)
	cm.mu.Unlock()
	require.Len(t, first.JoinSalt, media.JoinSalt3Len, "a join carries a 16-byte salt")

	guard := v2call.NewJoinGuard(v2call.JoinGuardConfig{RefuseDelay: time.Millisecond})
	admit := func(p signaling.JoinPayload) error {
		signer := newTestSigner()
		j := &callpb.Join{MediaKey: append([]byte(nil), signer.pub[:]...), JoinSalt: p.JoinSalt}
		return guard.Admit(context.Background(), "r1", [32]byte(id), j, time.Now().UnixMilli())
	}
	require.NoError(t, admit(first), "the first join is admitted")
	require.ErrorIs(t, admit(first), v2call.ErrJoinRefused, "a join with the old salt is a replay")

	// The answer is lost and the member joins the same room again: a fresh salt lets it in at once.
	cm.mu.Lock()
	cm.sendJoinLocked(room, cm.now())
	second := cm.joinPayloadLocked(room)
	cm.mu.Unlock()
	require.Len(t, second.JoinSalt, media.JoinSalt3Len)
	require.NotEqual(t, first.JoinSalt, second.JoinSalt, "every join attempt gets its own salt")
	require.NoError(t, admit(second), "the rejoin with the new salt passes")
}
