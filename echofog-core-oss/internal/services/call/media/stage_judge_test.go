package media

import (
	"crypto/ed25519"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// MSG-STAGE-1: the receiver is the judge (stage.md §6.2). In a stage call the dispatcher asks the judge about the broadcaster of
// every unit, from the clear header, before the unit is reassembled, opened or checked: a listener's flood costs a comparison
// and no memory, and cannot make the signature check run.

func (r *signRig) pendingUnits() int {
	r.d.reasm.mu.Lock()
	defer r.d.reasm.mu.Unlock()
	return len(r.d.reasm.pending)
}

// bigUnit is a unit of a speaker that does not fit in one fragment, so that it would sit in the reassembler.
func (r *signRig) bigUnit(t *testing.T, speaker types.PeerID, key []byte, priv ed25519.PrivateKey, seq uint32) [][]byte {
	t.Helper()
	body := []byte(strings.Repeat("v", 6000))
	if priv != nil {
		body = SignUnitPayload(&MediaPacket{Kind: FrameAudio, Seq: seq, Broadcaster: speaker, StreamID: "voice"}, body, priv)
	}
	frags, err := SealUnit(&MediaPacket{Kind: FrameAudio, Seq: seq, Broadcaster: speaker, StreamID: "voice", Payload: body}, key)
	require.NoError(t, err)
	require.Greater(t, len(frags), 1, "the test needs a unit of several fragments")
	return frags
}

func stageRig(t *testing.T) (*signRig, map[types.PeerID]ed25519.PublicKey, *atomic.Int32) {
	t.Helper()
	r := newSignRig(t, true)
	// the coordinator (mallory) tells the truth here: the lie is the listener's, not the coordinator's
	r.dir.set(r.carol, r.carolPub)
	signers := map[types.PeerID]ed25519.PublicKey{r.alice: r.alicePub, r.bob: r.bobPub, r.mallory: r.malloryPub, r.carol: r.carolPub}
	require.NoError(t, r.d.SetMediaKey(r.callKey, signers, r.past))
	var asked atomic.Int32
	// alice is the speaker; carol and mallory are listeners
	r.d.SetStageJudge(func(b types.PeerID) bool { asked.Add(1); return b == r.alice })
	return r, signers, &asked
}

// R1, R2: a listener's units, however many, are dropped at the first check: nothing is reassembled, opened or counted as forged
func TestStageJudgeDropsAListenersFloodBeforeReassemblyAndSignature(t *testing.T) {
	r, _, asked := stageRig(t)
	for seq := uint32(1); seq <= 200; seq++ {
		r.feed(t, r.carol, r.bigUnit(t, r.carol, r.callKey, r.carolPriv, seq)[0]) // the first fragment only: the rest never comes
		r.feed(t, r.carol, r.unit(t, r.carol, r.callKey, r.carolPriv, 1000+seq, "carol speaks"))
	}
	assert.Zero(t, r.played(), "a listener was heard")
	assert.Zero(t, r.pendingUnits(), "a listener's fragments were buffered (R2)")
	st := r.d.Stats()
	assert.Zero(t, st.Forged+st.DecryptFailures, "the signature check ran for a listener's unit (R1): the judge must come first")
	assert.Equal(t, uint64(400), st.StageDropped, "every unit is counted as dropped by the judge")
	assert.NotZero(t, asked.Load())

	// the speaker is heard, and the listener's flood did not hurt it
	r.feed(t, r.alice, r.unit(t, r.alice, r.callKey, r.alicePriv, 1, "alice speaks"))
	assert.Equal(t, 1, r.played())
}

// R3: a listener that claims the speaker's broadcaster ID passes the judge, and fails the signature
func TestStageJudgeLeavesTheSignatureToCatchAListenerWearingASpeakersID(t *testing.T) {
	r, _, _ := stageRig(t)
	r.feed(t, r.carol, r.unit(t, r.alice, r.callKey, r.carolPriv, 1, "carol as alice"))
	assert.Zero(t, r.played(), "a listener was heard under a speaker's ID (R3)")
	assert.Equal(t, uint64(1), r.d.Stats().Forged, "it was the signature that caught it")
	r.feed(t, r.alice, r.unit(t, r.alice, r.callKey, r.alicePriv, 2, "alice"))
	assert.Equal(t, 1, r.played())
}

// R43: a listener seals under the room key (every invited member knows it) with a speaker's ID: no signature, dropped
func TestStageJudgeAUnitUnderTheRoomKeyIsDroppedEvenWithASignersListForTheNewKey(t *testing.T) {
	r, _, _ := stageRig(t)
	r.feed(t, r.carol, r.unit(t, r.alice, r.roomKey, nil, 1, "under the room key, as alice"))
	r.feed(t, r.carol, r.unit(t, r.alice, r.roomKey, r.carolPriv, 2, "under the room key, signed by carol"))
	assert.Zero(t, r.played(), "a unit under the room key was played in a stage (R43)")
}

// R22: the sound and the picture of a stream of a listener go the same way (every kind, not only the voice)
func TestStageJudgeCutsEveryKindOfAListener(t *testing.T) {
	r, _, _ := stageRig(t)
	r.d.SetStreamWatching("s1", true)
	seal := func(kind FrameKind, who types.PeerID, priv ed25519.PrivateKey, seq uint32) []byte {
		body := SignUnitPayload(&MediaPacket{Kind: kind, Seq: seq, Broadcaster: who, StreamID: "s1"}, []byte("x"), priv)
		frags, err := SealUnit(&MediaPacket{Kind: kind, Seq: seq, Broadcaster: who, StreamID: "s1", Payload: body}, r.callKey)
		require.NoError(t, err)
		return frags[0]
	}
	// positive control: the same unit of the speaker is taken (so the test cannot pass because the path is closed for another reason)
	require.NoError(t, r.d.ProcessIncomingVideo(seal(FrameStreamAudio, r.alice, r.alicePriv, 1), r.alice))
	_, v := r.consumer.counts()
	require.Equal(t, 1, v, "the control unit of a speaker's stream was not taken: the test is not driving the path")
	for seq := uint32(10); seq < 20; seq++ {
		require.NoError(t, r.d.ProcessIncomingVideo(seal(FrameStreamAudio, r.carol, r.carolPriv, seq), r.carol))
		require.NoError(t, r.d.ProcessIncomingVideo(seal(FrameVideo, r.carol, r.carolPriv, seq), r.carol))
	}
	_, v = r.consumer.counts()
	assert.Equal(t, 1, v, "a listener's stream sound or picture was played (R22)")
	assert.Equal(t, uint64(20), r.d.Stats().StageDropped)
}

// the judge is open in an ordinary call and may be taken away again
func TestStageJudgeNilMeansEverybodyAndIsRemovable(t *testing.T) {
	r, _, _ := stageRig(t)
	r.d.SetStageJudge(nil)
	r.feed(t, r.carol, r.unit(t, r.carol, r.callKey, r.carolPriv, 1, "carol, open call"))
	assert.Equal(t, 1, r.played())
}
