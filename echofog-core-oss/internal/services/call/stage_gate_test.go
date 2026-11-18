package call

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// MSG-STAGE-1 (stage.md §6): the gates of the call manager. The sender's gate is a courtesy for an honest client; the receiver's
// judge is what the property rests on, and the call layer holds both.

func speakerOf(nd *testNode) media.StageJudge {
	return func(b types.PeerID) bool { return b == nd.id }
}

// R4: a listener's core sends nothing, says it is not speaking, and starts no stream, whatever the page does
func TestStageMutedClosesEveryRoadOfTheLocalNode(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 3)
	a, b := nodes[0], nodes[1]
	var mu sync.Mutex
	var says []bool
	b.cm.OnActiveSpeaker = func(speaker types.PeerID, speaking bool, db float32) {
		mu.Lock()
		defer mu.Unlock()
		if speaker == b.id {
			says = append(says, speaking)
		}
	}

	b.cm.SetStageMuted(true)
	require.True(t, b.cm.StageMuted())
	before := len(rawAudio(a))
	for i := 0; i < 10; i++ {
		require.NoError(t, b.cm.PublishAudio(rtpPacket(uint16(300+i), uint32(960*i), speech(60))))
	}
	b.cm.SetVADState(true, -20)
	time.Sleep(300 * time.Millisecond)
	assert.Equal(t, before, len(rawAudio(a)), "a listener's microphone reached the room (R4)")
	require.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(says) > 0 }, time.Second, 10*time.Millisecond)
	mu.Lock()
	for _, s := range says {
		assert.False(t, s, "a listener's core reported speaking")
	}
	mu.Unlock()
	err := b.cm.StartStream("b-screen", "screen", tree.StreamQuality{ID: "q", Width: 640, Height: 360, FPS: 15, BitrateKbps: 500})
	assert.True(t, errors.Is(err, ErrStageListener), "a listener started a stream: %v", err)
	err = b.cm.StartStream("b-cam", "camera", tree.StreamQuality{ID: "q", Width: 640, Height: 360, FPS: 15, BitrateKbps: 500})
	assert.True(t, errors.Is(err, ErrStageListener), "a listener started a camera: %v", err)

	// the word given back: the microphone is open again
	b.cm.SetStageMuted(false)
	require.NoError(t, b.cm.PublishAudio(rtpPacket(400, 0, speech(60))))
	require.Eventually(t, func() bool { return len(rawAudio(a)) > before }, 5*time.Second, 10*time.Millisecond, "the microphone did not come back")
}

// R22: a stream announced by a listener is dropped by the coordinator (and so by the members that it would reach), while
// the speaker's is taken
func TestStageJudgeDropsTheStreamAnnouncementOfAListener(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 3)
	coord, listener, speaker := nodes[0], nodes[1], nodes[2]
	require.Equal(t, coord.id, nodes[0].id)
	judge := func(bc types.PeerID) bool { return bc != listener.id }
	for _, nd := range nodes {
		nd.cm.SetStageJudge(judge)
	}
	q := tree.StreamQuality{ID: "q", Width: 640, Height: 360, FPS: 15, BitrateKbps: 500}
	// a modified listener: no gate of its own
	require.NoError(t, listener.cm.StartStream("l-screen", "screen", q))
	require.NoError(t, speaker.cm.StartStream("s-screen", "screen", q))
	known := func(nd *testNode, id string) bool {
		nd.cm.mu.RLock()
		defer nd.cm.mu.RUnlock()
		_, ok := nd.cm.activeRoom.announces[id]
		return ok
	}
	require.Eventually(t, func() bool { return known(coord, "s-screen") && known(speaker, "s-screen") }, 5*time.Second, 10*time.Millisecond,
		"the speaker's stream was not announced: the test is not driving the path")
	time.Sleep(300 * time.Millisecond)
	assert.False(t, known(coord, "l-screen"), "the coordinator took a listener's stream (R22)")
	assert.False(t, known(speaker, "l-screen"), "a member took a listener's stream (R22)")
}

// R51: the stage's state is the call's, and goes with it
func TestStageStateIsForgottenWhenTheCallIsLeft(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	b := nodes[1]
	b.cm.SetSignedOnly(true)
	b.cm.SetStageMuted(true)
	b.cm.SetStageJudge(func(types.PeerID) bool { return false })
	require.NoError(t, b.cm.LeaveRoom())
	assert.False(t, b.cm.StageMuted(), "the gate outlived the call")
	b.cm.mu.RLock()
	signedOnly, judge := b.cm.signedOnly, b.cm.stageJudge
	b.cm.mu.RUnlock()
	assert.False(t, signedOnly, "signedOnly outlived the call (R51)")
	assert.Nil(t, judge, "the judge outlived the call (R51)")
}

// R51: an ordinary call with an older node that does not sign is heard after a stage call was left
func TestAfterAStageCallAnOrdinaryCallIsHeardFromAnOlderNode(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	a, b := nodes[0], nodes[1]
	a.cm.SetSignedOnly(true)
	a.cm.SetStageJudge(speakerOf(b))
	require.NoError(t, a.cm.LeaveRoom())
	// the same manager, a new call: it starts by the ordinary rules
	require.NoError(t, a.cm.JoinRoom("room-2", a.id, make([]byte, 32), tree.PeerNodeProfile{UploadKbps: 40000, MaxRelayChildren: 2}))
	a.cm.mu.RLock()
	signedOnly := a.cm.signedOnly
	a.cm.mu.RUnlock()
	assert.False(t, signedOnly, "a new call started in stage rules (R51)")
	t.Cleanup(func() { _ = a.cm.LeaveRoom() })
}

// R50: between "the stage is on" and "a signed key is in force" the window is short and measured: the coordinator reissues the
// key at once, it does not wait for the next tick of the rekey timer
func TestTheCoordinatorReissuesASignedKeyAtOnceWhenTheStageStarts(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 3)
	coord := nodes[0]
	require.True(t, coordinatorOf(coord), "nodes[0] must be the coordinator")
	signedAt := func(nd *testNode) bool {
		nd.cm.mu.RLock()
		defer nd.cm.mu.RUnlock()
		r := nd.cm.activeRoom
		return r != nil && r.mediaKeySigners != nil
	}
	for _, nd := range nodes {
		nd.cm.SetSignedOnly(true)
	}
	start := time.Now()
	require.Eventually(t, func() bool {
		for _, nd := range nodes {
			if nd == coord && !signedAt(nd) {
				return false
			}
		}
		return true
	}, 5*time.Second, 5*time.Millisecond)
	window := time.Since(start)
	t.Logf("window between the switch and a signed key at the coordinator: %v", window)
	assert.Less(t, window, 400*time.Millisecond, "the signed key waited for the rekey timer instead of being reissued at once (R50)")
}

func coordinatorOf(nd *testNode) bool {
	nd.cm.mu.RLock()
	defer nd.cm.mu.RUnlock()
	return nd.cm.activeRoom != nil && nd.cm.activeRoom.IsCoordinator
}

// R49: a coordinator that cannot sign (an older node) in a stage is named, so the host's screen can say why the stage is mute
func TestAStageWhoseCoordinatorCannotSignIsNamed(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 3)
	coord, member := nodes[0], nodes[1]
	coord.cm.unsignedNode = true // the coordinator announces no signing key and hands out no signers
	member.cm.SetSignedOnly(true)
	coord.cm.SetSignedOnly(true)
	require.Eventually(t, func() bool { return member.cm.StageUnsigned() }, 5*time.Second, 10*time.Millisecond,
		"the member did not learn that the coordinator cannot sign (R49)")
	// and the coordinator did not fall back to an unsigned key for everybody
	coord.cm.mu.RLock()
	signers := coord.cm.activeRoom.mediaKeySigners
	coord.cm.mu.RUnlock()
	assert.NotNil(t, signers, "a coordinator in stage handed out a key without signatures")
}

// Н4 (U3a): a coordinator that cannot sign is replaced by a member that can: the stage is not left mute until the coordinator changes
// by itself
func TestAStageWhoseCoordinatorCannotSignGetsACoordinatorThatCan(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 4)
	coord := nodes[0]
	require.True(t, coordinatorOf(coord))
	coord.cm.unsignedNode = true
	for _, nd := range nodes {
		nd.cm.SetSignedOnly(true)
	}
	require.Eventually(t, func() bool {
		for _, nd := range nodes[1:] {
			s, ok := nd.cm.Snapshot()
			if !ok || s.Coordinator == coord.id || nd.cm.StageUnsigned() {
				return false
			}
		}
		return true
	}, 20*time.Second, 50*time.Millisecond, "the stage stayed mute under a coordinator that cannot sign")
}

// Н4: the coordinator's honesty is not a premise: a coordinator that announces a listener's stream (it has no judge, or is modified)
// does not put it on the members' books
func TestMembersDropAStreamAnnouncementOfAListenerThatTheCoordinatorFloods(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 3)
	coord, member, listener := nodes[0], nodes[1], nodes[2]
	require.True(t, coordinatorOf(coord))
	judge := func(bc types.PeerID) bool { return bc != listener.id }
	member.cm.SetStageJudge(judge) // the coordinator and the listener have none
	q := tree.StreamQuality{ID: "q", Width: 640, Height: 360, FPS: 15, BitrateKbps: 500}
	require.NoError(t, listener.cm.StartStream("l-screen", "screen", q))
	known := func(nd *testNode) bool {
		nd.cm.mu.RLock()
		defer nd.cm.mu.RUnlock()
		_, ok := nd.cm.activeRoom.announces["l-screen"]
		return ok
	}
	require.Eventually(t, func() bool { return known(coord) }, 5*time.Second, 10*time.Millisecond, "the control: the coordinator announces the stream")
	time.Sleep(300 * time.Millisecond)
	assert.False(t, known(member), "a member took a listener's stream from a coordinator that announced it")
}

// R50, member side: the members get the signed key too within the window
func TestMembersHoldASignedKeyWithinTheWindowOfTheSwitch(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 3)
	for _, nd := range nodes {
		nd.cm.SetSignedOnly(true)
	}
	start := time.Now()
	require.Eventually(t, func() bool {
		for _, nd := range nodes[1:] {
			nd.cm.mu.RLock()
			ok := nd.cm.activeRoom != nil && nd.cm.activeRoom.keySigners != nil
			nd.cm.mu.RUnlock()
			if !ok {
				return false
			}
		}
		return true
	}, 5*time.Second, 5*time.Millisecond)
	assert.Less(t, time.Since(start), 600*time.Millisecond, "the members waited for the rekey timer (R50)")
}
