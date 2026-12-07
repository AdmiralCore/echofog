package call

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// SEC-KF-2: nack and stream_feedback are member signals too. Both are already dropped further on when the sender is not
// our child on the stream; the membership gate drops a stranger's before it touches the room at all (a nack used to
// leave its key in room.seen first).
func TestNackAndStreamFeedbackAreMemberOnly(t *testing.T) {
	assert.True(t, memberOnly(signaling.ActionNack), "nack is not member-only")
	assert.True(t, memberOnly(signaling.ActionStreamFeedback), "stream_feedback is not member-only")

	nodes, _, _ := signedRoom(t, 2)
	b := nodes[0].cm
	strangerSigner := newTestSigner()
	stranger := strangerSigner.id()
	env, err := signaling.EncodeSignedSignal(strangerSigner, signaling.ActionNack, "room-1", stranger, 1,
		signaling.NackPayload{StreamID: "s1", Lost: []media.NackEntry{{Seq: 1}}})
	require.NoError(t, err)
	decoded, err := signaling.DecodeSignal(env)
	require.NoError(t, err)
	require.NoError(t, b.handleIncomingSignaling(env, stranger))
	b.mu.RLock()
	_, kept := b.activeRoom.seen[floodKey{stranger, decoded.MsgID}]
	b.mu.RUnlock()
	assert.False(t, kept, "a stranger's nack left its key in the room's seen set")
}

// kfStream puts stream s1 of nodes[0] on its own stream tree, with children as its viewers.
func kfStream(t *testing.T, nodes []*testNode, children ...*testNode) {
	t.Helper()
	b := nodes[0].cm
	b.mu.Lock()
	defer b.mu.Unlock()
	_, err := b.activeRoom.StreamEngine.RegisterStream("s1", nodes[0].id, "screen", 1000, tree.PeerNodeProfile{UploadKbps: 40000})
	require.NoError(t, err)
	for _, c := range children {
		_, err = b.activeRoom.StreamEngine.Subscribe("s1", c.id, tree.PeerNodeProfile{UploadKbps: 40000})
		require.NoError(t, err)
		require.Contains(t, b.activeRoom.StreamEngine.GetDownstream("s1", nodes[0].id), c.id)
	}
	b.activeRoom.localStreams["s1"] = signaling.StreamAnnouncePayload{StreamID: "s1", Broadcaster: nodes[0].id, MediaType: "screen"}
}

// SEC-KF-1 З1: a keyframe request goes one hop up the stream's tree, to the sender's parent. Only a direct child on that
// stream may make this node serve or pass one on: a member that does not watch the stream (or sits under another
// parent) neither makes the broadcaster cut an IDR nor uses up the interval its child's request needs.
func TestKeyframeRequestOnlyFromADirectChild(t *testing.T) {
	nodes, signers, _ := signedRoom(t, 3)
	b := nodes[0].cm
	kfStream(t, nodes, nodes[1])
	before := b.KeyframesServed()

	sendSigned(t, b, signers[2], nodes[2].id, signaling.ActionKeyframeRequest, 1, "s1")
	serveGathered(b)
	assert.Equal(t, before, b.KeyframesServed(), "a member that is not our child on the stream made us serve a keyframe")

	sendSigned(t, b, signers[1], nodes[1].id, signaling.ActionKeyframeRequest, 2, "s1")
	serveGathered(b)
	assert.Equal(t, before+1, b.KeyframesServed(), "our child's request was not served")
}

// A relay passes a keyframe request one hop up only for its own child: a member that is not under it on the stream
// does not make it ask its parent.
func TestRelayPassesKeyframeRequestOnlyForItsChild(t *testing.T) {
	nodes, signers, _ := signedRoom(t, 3)
	relay := nodes[1].cm
	relay.mu.Lock()
	_, err := relay.activeRoom.StreamEngine.RegisterStream("s1", nodes[0].id, "screen", 1000, tree.PeerNodeProfile{UploadKbps: 40000})
	require.NoError(t, err)
	_, err = relay.activeRoom.StreamEngine.Subscribe("s1", nodes[1].id, tree.PeerNodeProfile{UploadKbps: 40000, MaxRelayChildren: 2})
	require.NoError(t, err)
	relay.mu.Unlock()
	sent := func() time.Time {
		relay.mu.RLock()
		defer relay.mu.RUnlock()
		return relay.activeRoom.keyframeSent["s1"]
	}

	sendSigned(t, relay, signers[2], nodes[2].id, signaling.ActionKeyframeRequest, 1, "s1")
	assert.True(t, sent().IsZero(), "a member that is not the relay's child made it ask its parent for a keyframe")
}

// SEC-CALL-2 З1: a tree manifest and a coordinator heartbeat name their sender the coordinator. A stranger with a session
// and the call ID sends each at our epoch + 1, inside the epoch bound: it is the membership check that refuses them.
func TestStrangerManifestAndHeartbeatAtEpochPlusOneAreRefused(t *testing.T) {
	nodes, _, _ := signedRoom(t, 3)
	member := nodes[1]
	strangerSigner := newTestSigner()
	stranger := strangerSigner.id()
	send := func(a signaling.SignalAction, e uint64, payload any) {
		env, err := signaling.EncodeSignedSignal(strangerSigner, a, "room-1", stranger, e, payload)
		require.NoError(t, err)
		require.NoError(t, member.cm.handleIncomingSignaling(env, stranger))
	}

	_, epoch := roomEpoch(member)
	send(signaling.ActionTreeManifest, epoch+1, tree.BuildVoiceTopology("room-1", epoch+1, stranger, nil))
	coord, now := roomEpoch(member)
	assert.Equal(t, nodes[0].id, coord, "a stranger's tree manifest at epoch+1 took the lead")
	assert.Equal(t, epoch, now, "a stranger's tree manifest moved the epoch")

	send(signaling.ActionCoordinatorHeartbeat, epoch+1, signaling.CoordinatorHeartbeatPayload{})
	coord, now = roomEpoch(member)
	assert.Equal(t, nodes[0].id, coord, "a stranger's heartbeat at epoch+1 took the lead")
	assert.Equal(t, epoch, now, "a stranger's heartbeat moved the epoch")
}

// In a call with a door, a seat whose account the group log no longer lets speak may not take the lead with a
// coordinator heartbeat, although the call layer still knows it. The same heartbeat from an account the log lets speak
// is taken: it is the log that refuses the first.
func TestDoorHeartbeatFromAnAccountTheLogDropsIsRefused(t *testing.T) {
	h := newDoorHarness(t)
	m, nodes := doorRoom(t, h, 3)
	starter, a, b := nodes[0], nodes[1], nodes[2]
	joinAsStarter(t, h, starter)
	h.seat(t, starter, a)
	bacc := h.seat(t, starter, b)
	require.Eventually(t, func() bool {
		a.cm.mu.RLock()
		defer a.cm.mu.RUnlock()
		mf := a.cm.activeRoom.VoiceManifest
		if mf == nil {
			return false
		}
		_, in := mf.Profiles[b.id]
		return in && a.cm.activeRoom.joined
	}, testutil.Slow(5*time.Second), 20*time.Millisecond, "b is not in a's manifest")

	h.log.mu.Lock()
	delete(h.log.members, bacc.node) // b's account left the group; the call layer has not heard yet
	h.log.mu.Unlock()
	holdTicks(t, m, nodes...)
	silentFor(a, time.Minute)
	bs := b.cm.signer.(*testSigner)
	heartbeat := func(e uint64) {
		env, err := signaling.EncodeSignedSignal(bs, signaling.ActionCoordinatorHeartbeat, h.callID, b.id, e, signaling.CoordinatorHeartbeatPayload{})
		require.NoError(t, err)
		require.NoError(t, a.cm.handleIncomingSignaling(env, b.id))
	}
	_, epoch := roomEpoch(a)
	heartbeat(epoch + 1)
	coord, now := roomEpoch(a)
	assert.Equal(t, starter.id, coord, "an account the log dropped took the lead with a heartbeat")
	assert.Equal(t, epoch, now)

	h.log.mu.Lock()
	h.log.members[bacc.node] = true
	h.log.mu.Unlock()
	heartbeat(epoch + 2)
	coord, _ = roomEpoch(a)
	assert.Equal(t, b.id, coord, "a seated member's heartbeat at a higher epoch was refused")
}
