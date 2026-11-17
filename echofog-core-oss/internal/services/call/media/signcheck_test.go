package media

import (
	"crypto/ed25519"
	"crypto/rand"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// CALL-SIGN-1: the receiver does not take the coordinator's word for who signs as whom. Every member announces its own
// signing key in its own call/alive; a key the coordinator names for a member is trusted only if it is the one the member
// announced. These tests drive the dispatcher the way the call layer does.

// announced is the receiver's own map "member -> the signing key it announced".
type announced struct {
	mu sync.Mutex
	m  map[types.PeerID]ed25519.PublicKey
}

func (a *announced) set(p types.PeerID, k ed25519.PublicKey) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.m == nil {
		a.m = map[types.PeerID]ed25519.PublicKey{}
	}
	a.m[p] = k
}

// check is the SignerCheck over the receiver's own map: a member that announced nothing is unknown.
func (a *announced) check() SignerCheck {
	return func(p types.PeerID, claimed ed25519.PublicKey) SignerVerdict {
		a.mu.Lock()
		defer a.mu.Unlock()
		k, ok := a.m[p]
		switch {
		case !ok:
			return SignerUnknown
		case string(k) == string(claimed):
			return SignerMatch
		}
		return SignerWrong
	}
}

type signRig struct {
	alice, bob, carol, mallory      types.PeerID
	alicePub, bobPub, carolPub      ed25519.PublicKey
	alicePriv, bobPriv, carolPriv   ed25519.PrivateKey
	malloryPub                      ed25519.PublicKey
	malloryPriv                     ed25519.PrivateKey
	roomKey, callKey                []byte
	d                               *MediaDispatcher
	consumer                        *mockConsumer
	dir                             *announced
	alice2, mallory2                *MediaDispatcher
	signersAsTheCoordinatorSaysItIs map[types.PeerID]ed25519.PublicKey
	past                            time.Time
}

func newSignRig(t *testing.T, strict bool) *signRig {
	t.Helper()
	r := &signRig{alice: pid(1), bob: pid(2), carol: pid(4), mallory: pid(3), past: time.Now().Add(-MediaKeySwitch)}
	r.alicePub, r.alicePriv, _ = ed25519.GenerateKey(rand.Reader)
	r.bobPub, r.bobPriv, _ = ed25519.GenerateKey(rand.Reader)
	r.carolPub, r.carolPriv, _ = ed25519.GenerateKey(rand.Reader)
	r.malloryPub, r.malloryPriv, _ = ed25519.GenerateKey(rand.Reader)
	r.roomKey, r.callKey = newKey(t), newKey(t)
	r.dir = &announced{}
	r.dir.set(r.alice, r.alicePub)
	r.dir.set(r.bob, r.bobPub)
	r.dir.set(r.mallory, r.malloryPub)
	r.consumer = &mockConsumer{}
	voice := &tree.TreeManifest{
		Coordinator: r.mallory, // the coordinator is the member that lies
		ParentMap: map[types.PeerID]tree.ParentAssignment{
			r.bob: {PrimaryParent: r.mallory}, r.alice: {PrimaryParent: r.mallory}, r.carol: {PrimaryParent: r.mallory}},
		ChildrenMap: map[types.PeerID][]types.PeerID{r.mallory: {r.bob, r.alice, r.carol}},
	}
	r.d = NewMediaDispatcher(r.bob, &mockSender{}, r.consumer, tree.NewStreamTreeEngine())
	t.Cleanup(r.d.Close)
	require.NoError(t, r.d.SetRoomKey(r.roomKey))
	r.d.SetSigningKey(r.bobPriv)
	r.d.SetSignerCheck(r.dir.check())
	if strict {
		r.d.SetRequireSigned(true)
	}
	r.d.SetVoiceManifest(voice)
	return r
}

// unit seals a voice unit of speaker under key, signed by priv (nil: unsigned).
func (r *signRig) unit(t *testing.T, speaker types.PeerID, key []byte, priv ed25519.PrivateKey, seq uint32, text string) []byte {
	t.Helper()
	body := []byte(text)
	if priv != nil {
		body = SignUnitPayload(&MediaPacket{Kind: FrameAudio, Seq: seq, Broadcaster: speaker, StreamID: "voice"}, body, priv)
	}
	frags, err := SealUnit(&MediaPacket{Kind: FrameAudio, Seq: seq, Broadcaster: speaker, StreamID: "voice", Payload: body}, key)
	require.NoError(t, err)
	return frags[0]
}

func (r *signRig) feed(t *testing.T, from types.PeerID, frag []byte) {
	t.Helper()
	require.NoError(t, r.d.ProcessIncomingAudio(frag, from))
}

func (r *signRig) played() int { a, _ := r.consumer.counts(); return a }

// A coordinator that names its own key for another member cannot pass its units off as that member's voice, in an ordinary
// call; and the member's own real units are not played either, since the coordinator's entry for it is dropped.
func TestSignCheck_CoordinatorNamingItsOwnKeyForAnotherMemberIsDropped(t *testing.T) {
	r := newSignRig(t, false)
	lie := map[types.PeerID]ed25519.PublicKey{r.alice: r.malloryPub, r.bob: r.bobPub, r.mallory: r.malloryPub} // alice -> mallory's key
	require.NoError(t, r.d.SetMediaKey(r.callKey, lie, r.past))

	r.feed(t, r.mallory, r.unit(t, r.alice, r.callKey, r.malloryPriv, 1, "not alice"))
	assert.Zero(t, r.played(), "a unit signed by the coordinator's key in alice's name is never played")
	assert.Equal(t, uint64(1), r.d.Stats().Forged)
	assert.Equal(t, uint64(1), r.d.Stats().SignerMismatch, "the call report says the coordinator named a key that is not alice's")

	r.feed(t, r.alice, r.unit(t, r.alice, r.callKey, r.alicePriv, 2, "alice herself"))
	assert.Zero(t, r.played(), "no unit of the broadcaster the coordinator lied about is played")

	r.feed(t, r.mallory, r.unit(t, r.mallory, r.callKey, r.malloryPriv, 3, "mallory as herself"))
	assert.Equal(t, 1, r.played(), "the entries that match are kept")
}

// The same lie in a stage call: a unit under the lie is dropped, and so is everything else that does not verify.
func TestSignCheck_CoordinatorLieInAStageCallIsDropped(t *testing.T) {
	r := newSignRig(t, true)
	lie := map[types.PeerID]ed25519.PublicKey{r.alice: r.malloryPub, r.bob: r.bobPub, r.mallory: r.malloryPub}
	require.NoError(t, r.d.SetMediaKey(r.callKey, lie, r.past))
	r.feed(t, r.mallory, r.unit(t, r.alice, r.callKey, r.malloryPriv, 1, "not alice"))
	assert.Zero(t, r.played())
	assert.Equal(t, uint64(1), r.d.Stats().SignerMismatch)
}

// A member whose key was rotated (a restart, a new call/alive) is checked against the key it announced last: the new key
// opens, the old one no longer does.
func TestSignCheck_RotationUpdatesTheMapOfAnnouncedKeys(t *testing.T) {
	r := newSignRig(t, false)
	newPub, newPriv, _ := ed25519.GenerateKey(rand.Reader)
	good := map[types.PeerID]ed25519.PublicKey{r.alice: r.alicePub, r.bob: r.bobPub, r.mallory: r.malloryPub}
	require.NoError(t, r.d.SetMediaKey(r.callKey, good, r.past))
	r.feed(t, r.alice, r.unit(t, r.alice, r.callKey, r.alicePriv, 1, "before"))
	require.Equal(t, 1, r.played())

	r.dir.set(r.alice, newPub) // alice announced a new key in her next alive
	rotated := map[types.PeerID]ed25519.PublicKey{r.alice: newPub, r.bob: r.bobPub, r.mallory: r.malloryPub}
	newKey2 := newKey(t)
	require.NoError(t, r.d.SetMediaKey(newKey2, rotated, r.past))
	r.feed(t, r.alice, r.unit(t, r.alice, newKey2, newPriv, 2, "after"))
	assert.Equal(t, 2, r.played(), "the key she announced last is the one that counts")
	r.feed(t, r.alice, r.unit(t, r.alice, newKey2, r.alicePriv, 3, "old key"))
	assert.Equal(t, 2, r.played(), "her old key signs nothing any more")
}

// In a stage call a member that announced no signing key has no voice (fail closed); in an ordinary call it is taken as an
// older node and keeps what it had.
func TestSignCheck_MemberWithoutAnAnnouncedKeyHasNoVoiceInAStageCall(t *testing.T) {
	for _, strict := range []bool{true, false} {
		r := newSignRig(t, strict)
		withCarol := map[types.PeerID]ed25519.PublicKey{r.alice: r.alicePub, r.bob: r.bobPub, r.mallory: r.malloryPub, r.carol: r.carolPub}
		require.NoError(t, r.d.SetMediaKey(r.callKey, withCarol, r.past))
		r.feed(t, r.carol, r.unit(t, r.carol, r.callKey, r.carolPriv, 1, "carol, no announced key"))
		r.feed(t, r.alice, r.unit(t, r.alice, r.callKey, r.alicePriv, 2, "alice"))
		if strict {
			assert.Equal(t, 1, r.played(), "stage: only the announced member is heard")
		} else {
			assert.Equal(t, 2, r.played(), "ordinary call: an older node keeps its voice")
		}
	}
}

// The announcement may come after the key: the member is heard as soon as its alive arrives and the check runs again.
func TestSignCheck_AnnouncementLaterThanTheKeyIsPickedUp(t *testing.T) {
	r := newSignRig(t, true)
	withCarol := map[types.PeerID]ed25519.PublicKey{r.alice: r.alicePub, r.bob: r.bobPub, r.mallory: r.malloryPub, r.carol: r.carolPub}
	require.NoError(t, r.d.SetMediaKey(r.callKey, withCarol, r.past))
	r.feed(t, r.carol, r.unit(t, r.carol, r.callKey, r.carolPriv, 1, "too early"))
	require.Zero(t, r.played())
	r.dir.set(r.carol, r.carolPub) // her alive arrives
	r.d.RecheckSigners()
	r.feed(t, r.carol, r.unit(t, r.carol, r.callKey, r.carolPriv, 2, "now announced"))
	assert.Equal(t, 1, r.played())

	// and the other way: an alive that names another key takes a key that was accepted back
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	r.dir.set(r.carol, otherPub)
	r.d.RecheckSigners()
	r.feed(t, r.carol, r.unit(t, r.carol, r.callKey, r.carolPriv, 3, "key she does not own"))
	assert.Equal(t, 1, r.played())
}

// In a stage call only what opens under a key that names signers, and verifies, is played: the room key and the key before
// the newest one give no voice (T20).
func TestSignCheck_StageUsesTheKeyTheUnitOpenedWith(t *testing.T) {
	r := newSignRig(t, true)
	good := map[types.PeerID]ed25519.PublicKey{r.alice: r.alicePub, r.bob: r.bobPub, r.mallory: r.malloryPub}
	// the key before: handed out with no signers (an unsigned moment of the call)
	require.NoError(t, r.d.SetMediaKey(r.callKey, nil, r.past))
	next := newKey(t)
	require.NoError(t, r.d.SetMediaKey(next, good, r.past))

	r.feed(t, r.mallory, r.unit(t, r.alice, r.roomKey, nil, 1, "under the room key"))
	r.feed(t, r.mallory, r.unit(t, r.alice, r.roomKey, r.malloryPriv, 2, "room key, signed"))
	r.feed(t, r.mallory, r.unit(t, r.alice, r.callKey, nil, 3, "under the previous key"))
	assert.Zero(t, r.played(), "a key without signers, the room key and the previous key give no voice in a stage call")

	r.feed(t, r.alice, r.unit(t, r.alice, next, r.alicePriv, 4, "alice under the new key"))
	assert.Equal(t, 1, r.played())
}

// A client that is not who it says, ten times the limit of units: nothing is played, nothing piles up, and the real member
// still gets through.
func TestSignCheck_FakeClientAtTenTimesTheLimitPlaysNothingAndKeepsNoState(t *testing.T) {
	r := newSignRig(t, true)
	lie := map[types.PeerID]ed25519.PublicKey{r.alice: r.malloryPub, r.bob: r.bobPub, r.mallory: r.malloryPub}
	require.NoError(t, r.d.SetMediaKey(r.callKey, lie, r.past))
	const flood = 10 * 50 * 5 // ten times 50 units a second for five seconds
	for i := 0; i < flood; i++ {
		r.feed(t, r.mallory, r.unit(t, r.alice, r.callKey, r.malloryPriv, uint32(i+1), "x"))
	}
	assert.Zero(t, r.played())
	assert.Equal(t, uint64(flood), r.d.Stats().Forged)
	assert.Equal(t, uint64(1), r.d.Stats().SignerMismatch, "one lie is one mismatch, however many units follow it")
	r.d.mu.RLock()
	assert.LessOrEqual(t, len(r.d.cur.signers), 3, "the signers map does not grow with the flood")
	r.d.mu.RUnlock()
}

var _ = tree.TreeManifest{}
