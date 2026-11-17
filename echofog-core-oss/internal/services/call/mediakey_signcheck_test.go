package call

import (
	"crypto/rand"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// nodesDir is the directory of the test: the key each member announced is the one its own call layer holds, which is
// what its own call/alive would carry.
type nodesDir struct {
	mu    sync.Mutex
	nodes []*testNode
	keys  map[types.PeerID][]byte
	skip  map[types.PeerID]bool // members that announce nothing (older nodes)
}

// announce reads the key each member would announce (outside every call-layer lock: the directory must not call back).
func (d *nodesDir) announce(callID string) {
	nodes := d.nodes
	keys := map[types.PeerID][]byte{}
	for _, nd := range nodes {
		if k := nd.cm.SignPublic(callID); k != nil {
			keys[nd.id] = k
		}
	}
	d.mu.Lock()
	d.keys = keys
	d.mu.Unlock()
	for _, nd := range nodes {
		nd.cm.SignKeysChanged(callID)
	}
}

func (d *nodesDir) SignKeyOf(callID string, peer types.PeerID) ([]byte, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.skip[peer] {
		return nil, false
	}
	k, ok := d.keys[peer]
	return k, ok
}

func signRoom(t *testing.T, n int, dir *nodesDir, strict bool) []*testNode {
	t.Helper()
	m := newMesh()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	nodes := make([]*testNode, n)
	for i := range nodes {
		s := newTestSigner()
		cm := newCallManager(meshPort{m, s.id()}, s, s.id())
		log := &mediaLog{units: make(map[string]map[uint32]bool)}
		cm.OnMedia = log.tap
		cm.SetSignDirectory(dir)
		cm.SetSignedOnly(strict)
		nodes[i] = &testNode{cm: cm, id: s.id(), log: log}
		m.mu.Lock()
		m.nodes[s.id()] = cm
		m.mu.Unlock()
	}
	dir.nodes = nodes
	for _, nd := range nodes {
		require.NoError(t, nd.cm.JoinRoom("room-1", nodes[0].id, key, tree.PeerNodeProfile{UploadKbps: 40000, MaxRelayChildren: 2}))
	}
	t.Cleanup(func() {
		for _, nd := range nodes {
			_ = nd.cm.LeaveRoom()
		}
	})
	dir.announce("room-1")
	require.Eventually(t, func() bool {
		ids := sendKeyIDs(nodes, nil)
		for _, c := range ids {
			return c == n && roomConverged(nodes, nil)
		}
		return false
	}, 10*time.Second, 50*time.Millisecond, "the members never moved to a shared signed key")
	return nodes
}

// lieAbout makes the coordinator, a modified node, name its own key for victim in the next key it hands out.
func lieAbout(t *testing.T, coord, victim *testNode) {
	t.Helper()
	coord.cm.mu.Lock()
	room := coord.cm.activeRoom
	own := coord.cm.signPublicLocked(room)
	room.memberSK[victim.id] = append([]byte(nil), own...)
	room.rekeyAt = time.Now()
	coord.cm.mu.Unlock()
}

// A coordinator that is a member can sign a unit with its own key and name that key for another member: a receiver that
// took the coordinator's list at its word played it as the other member's voice. Now it checks the list against what the
// member announced itself.
func TestRoom_ReceiverDoesNotTakeTheCoordinatorsWordForAMembersSigningKey(t *testing.T) {
	dir := &nodesDir{}
	nodes := signRoom(t, 3, dir, false)
	coord, watcher, victim := nodes[0], nodes[1], nodes[2]

	lieAbout(t, coord, victim)
	require.Eventually(t, func() bool { return watcher.cm.dispatcher().Stats().SignerMismatch >= 1 },
		10*time.Second, 50*time.Millisecond, "the receiver never noticed the coordinator naming a key the member did not announce")

	// the coordinator seals and signs a unit in the victim's name, with its own key
	coord.cm.mu.RLock()
	priv := coord.cm.activeRoom.signPriv
	coord.cm.mu.RUnlock()
	hdr := &media.MediaPacket{Kind: media.FrameAudio, Seq: 900, Broadcaster: victim.id, StreamID: "voice"}
	body := media.SignUnitPayload(hdr, []byte("the victim never said this"), priv)
	hdr.Payload = body
	require.True(t, watcher.cm.dispatcher() != nil)
	key := coord.cm.activeRoomKeyForTest()
	frags, err := media.SealUnit(hdr, key)
	require.NoError(t, err)
	before := watcher.log.count(media.FrameAudio, victim.id, "voice")
	require.NoError(t, watcher.cm.dispatcher().ProcessIncomingAudio(frags[0], coord.id))
	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, before, watcher.log.count(media.FrameAudio, victim.id, "voice"), "a unit the coordinator signed in the victim's name was played")
	assert.NotZero(t, watcher.cm.dispatcher().Stats().Forged)
}

// A member that announced no signing key (an older node) keeps its voice in an ordinary call, and has none in a stage call.
func TestRoom_OlderNodeKeepsItsVoiceInAnOrdinaryCallAndHasNoneOnAStage(t *testing.T) {
	for _, strict := range []bool{false, true} {
		dir := &nodesDir{skip: map[types.PeerID]bool{}}
		nodes := signRoomWithSilent(t, dir, strict)
		speaker, listener := nodes[2], nodes[1]
		before := listener.log.count(media.FrameAudio, speaker.id, "voice")
		_ = speaker.cm.dispatcher().BroadcastLocalAudio([]byte("hello"))
		time.Sleep(500 * time.Millisecond)
		heard := listener.log.count(media.FrameAudio, speaker.id, "voice") > before
		assert.Equal(t, !strict, heard, "strict=%v", strict)
	}
}

func signRoomWithSilent(t *testing.T, dir *nodesDir, strict bool) []*testNode {
	t.Helper()
	// the third member announces nothing: it is the one the directory does not know
	m := newMesh()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	nodes := make([]*testNode, 3)
	for i := range nodes {
		s := newTestSigner()
		cm := newCallManager(meshPort{m, s.id()}, s, s.id())
		log := &mediaLog{units: make(map[string]map[uint32]bool)}
		cm.OnMedia = log.tap
		if i != 2 {
			cm.SetSignDirectory(dir)
			cm.SetSignedOnly(strict)
		}
		nodes[i] = &testNode{cm: cm, id: s.id(), log: log}
		m.mu.Lock()
		m.nodes[s.id()] = cm
		m.mu.Unlock()
	}
	dir.nodes = nodes
	dir.skip[nodes[2].id] = true
	for _, nd := range nodes {
		require.NoError(t, nd.cm.JoinRoom("room-1", nodes[0].id, key, tree.PeerNodeProfile{UploadKbps: 40000, MaxRelayChildren: 2}))
	}
	t.Cleanup(func() {
		for _, nd := range nodes {
			_ = nd.cm.LeaveRoom()
		}
	})
	dir.announce("room-1")
	require.Eventually(t, func() bool { return roomConverged(nodes, nil) }, 10*time.Second, 50*time.Millisecond)
	time.Sleep(rekeyDelay + media.MediaKeySwitch + 500*time.Millisecond)
	return nodes
}

// activeRoomKeyForTest is the media key the active room sends with now.
func (m *CallManager) activeRoomKeyForTest() []byte {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]byte(nil), m.activeRoom.mediaKey...)
}

// A directory set after the key was handed out still judges it: the lie that is already in the dispatcher is dropped.
func TestRoom_DirectorySetAfterTheKeyWasHandedOutStillJudgesIt(t *testing.T) {
	dir := &nodesDir{}
	nodes := signRoom(t, 3, dir, false)
	coord, watcher, victim := nodes[0], nodes[1], nodes[2]
	// the watcher forgets its directory, hears the lie, and gets the directory back
	watcher.cm.SetSignDirectory(nil)
	epoch := func(n *testNode) uint64 {
		n.cm.mu.RLock()
		defer n.cm.mu.RUnlock()
		return n.cm.activeRoom.keyEpoch
	}
	before := epoch(coord)
	lieAbout(t, coord, victim)
	require.Eventually(t, func() bool { return epoch(coord) > before && epoch(watcher) == epoch(coord) },
		10*time.Second, 50*time.Millisecond, "the lie's key never reached the watcher")
	assert.Zero(t, watcher.cm.dispatcher().Stats().SignerMismatch, "without a directory nothing is judged")
	watcher.cm.SetSignDirectory(dir)
	assert.GreaterOrEqual(t, watcher.cm.dispatcher().Stats().SignerMismatch, uint64(1), "the directory judges the key already held")
}
