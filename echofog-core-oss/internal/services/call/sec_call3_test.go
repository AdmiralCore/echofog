package call

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/internal/testutil"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// SEC-CALL-3: a member of a call does not take the lead from a coordinator that is still heard. A claim is taken
// when the receiver's own coordinator is silent, in the order of the standbys, or when that coordinator hands the
// lead over itself. A coordinator believes in another half only as far as the members it lost.

// callOf is a converged room with signers whose loops are held: the nodes do only what the test makes them do.
func callOf(t *testing.T, n int) ([]*testNode, []*testSigner) {
	t.Helper()
	nodes, signers, m := signedRoom(t, n)
	holdTicks(t, m, nodes...)
	return nodes, signers
}

// silentFor makes nd have heard its coordinator last d ago.
func silentFor(nd *testNode, d time.Duration) {
	nd.cm.mu.Lock()
	defer nd.cm.mu.Unlock()
	nd.cm.activeRoom.LastCoordPulse = nd.cm.now().Add(-d)
}

// inLine returns the indexes of the nodes in the order of nd's standbys.
func inLine(t *testing.T, nd *testNode, nodes []*testNode) []int {
	t.Helper()
	nd.cm.mu.RLock()
	defer nd.cm.mu.RUnlock()
	var out []int
	for _, p := range nd.cm.activeRoom.VoiceManifest.StandbyCoordinators {
		for i, x := range nodes {
			if x.id == p {
				out = append(out, i)
			}
		}
	}
	require.Len(t, out, len(nodes)-1)
	return out
}

// claims sends to victim each way there is to claim the lead, as the member at index c, one epoch ahead, with the
// largest half it can make up, and calls check after each.
func claims(t *testing.T, nodes []*testNode, signers []*testSigner, victim *testNode, c int, check func(claim string)) {
	t.Helper()
	id, s := nodes[c].id, signers[c]
	epoch := func() uint64 { _, e := roomEpoch(victim); return e + 1 }
	profiles := []tree.PeerNodeProfile{{PeerID: id, UploadKbps: 40000}}
	for i := 0; i < 50; i++ {
		profiles = append(profiles, tree.PeerNodeProfile{PeerID: newTestSigner().id(), UploadKbps: 4000})
	}
	e := epoch()
	sendSigned(t, victim.cm, s, id, signaling.ActionCoordinatorElection, e, id)
	check("coordinator_election")
	e = epoch()
	sendSigned(t, victim.cm, s, id, signaling.ActionTreeManifest, e, tree.BuildVoiceTopology("room-1", e, id, profiles))
	check("tree_manifest")
	e = epoch()
	sendSigned(t, victim.cm, s, id, signaling.ActionCoordinatorHeartbeat, e,
		signaling.CoordinatorHeartbeatPayload{Coordinator: id, Epoch: e, Members: 1000})
	check("coordinator_heartbeat with 1000 members")
	e = epoch()
	sendSigned(t, victim.cm, s, id, signaling.ActionRoomSync, e, signaling.RoomSyncPayload{Voice: tree.BuildVoiceTopology("room-1", e, id, profiles)})
	check("room_sync with 51 profiles")
}

func refused(t *testing.T, nodes []*testNode, victim *testNode) func(string) {
	_, epoch := roomEpoch(victim)
	return func(claim string) {
		t.Helper()
		coord, now := roomEpoch(victim)
		require.Equal(t, nodes[0].id, coord, "%s took the lead from a coordinator that is heard", claim)
		require.Equal(t, epoch, now, "%s moved the epoch", claim)
	}
}

// 1. A member that hears its coordinator follows no other claim.
func TestAMemberThatHearsItsCoordinatorTakesNoOtherClaim(t *testing.T) {
	nodes, signers := callOf(t, 4)
	line := inLine(t, nodes[1], nodes)
	victim, claimant := nodes[line[1]], line[0] // even the first in line
	silentFor(victim, 0)
	claims(t, nodes, signers, victim, claimant, refused(t, nodes, victim))
}

// 2. Nor does the coordinator itself while it hears its members, whatever half the claim makes up.
func TestACoordinatorThatHearsItsMembersTakesNoClaim(t *testing.T) {
	nodes, signers := callOf(t, 4)
	claims(t, nodes, signers, nodes[0], 2, refused(t, nodes, nodes[0]))
}

// 3. With the coordinator silent the first in line is taken at once, the third only after its place, and is taken.
func TestASilentCoordinatorIsReplacedInTheOrderOfTheStandbys(t *testing.T) {
	nodes, signers := callOf(t, 4)
	line := inLine(t, nodes[1], nodes)
	first, victim, third := line[0], nodes[line[1]], line[2]
	elect := func(c int) types.PeerID {
		_, e := roomEpoch(victim)
		sendSigned(t, victim.cm, signers[c], nodes[c].id, signaling.ActionCoordinatorElection, e+1, nodes[c].id)
		coord, _ := roomEpoch(victim)
		return coord
	}

	silentFor(victim, coordinatorTimeout/2-300*time.Millisecond)
	require.Equal(t, nodes[0].id, elect(first), "a claim before the coordinator was silent long enough")
	silentFor(victim, coordinatorTimeout/2+2*electionWait-300*time.Millisecond)
	require.Equal(t, nodes[0].id, elect(third), "the third in line was taken before its place")
	silentFor(victim, coordinatorTimeout/2+2*electionWait+100*time.Millisecond)
	require.Equal(t, nodes[third].id, elect(third), "the third in line was not taken at its place")
}

func TestTheFirstInLineIsTakenAsSoonAsTheCoordinatorIsSilent(t *testing.T) {
	nodes, signers := callOf(t, 4)
	line := inLine(t, nodes[1], nodes)
	first, victim := line[0], nodes[line[1]]
	_, e := roomEpoch(victim)
	silentFor(victim, coordinatorTimeout/2+100*time.Millisecond)
	sendSigned(t, victim.cm, signers[first], nodes[first].id, signaling.ActionCoordinatorElection, e+1, nodes[first].id)
	coord, _ := roomEpoch(victim)
	assert.Equal(t, nodes[first].id, coord)
}

// 4. A coordinator that left is silent at once: whoever claims the lead is taken.
func TestAfterTheCoordinatorLeftAClaimIsTakenAtOnce(t *testing.T) {
	nodes, signers := callOf(t, 4)
	line := inLine(t, nodes[1], nodes)
	victim, third := nodes[line[1]], line[2]
	silentFor(victim, 0)
	_, e := roomEpoch(victim)
	sendSigned(t, victim.cm, signers[0], nodes[0].id, signaling.ActionLeave, e, nil)
	sendSigned(t, victim.cm, signers[third], nodes[third].id, signaling.ActionCoordinatorElection, e+1, nodes[third].id)
	coord, _ := roomEpoch(victim)
	assert.Equal(t, nodes[third].id, coord)
}

// 5. The coordinator the receiver follows may hand the lead over: the member goes with it at once.
func TestACoordinatorHandsItsMembersOver(t *testing.T) {
	nodes, signers := callOf(t, 4)
	victim, next := nodes[1], nodes[2].id
	silentFor(victim, 0)
	_, e := roomEpoch(victim)
	sendSigned(t, victim.cm, signers[0], nodes[0].id, signaling.ActionCoordinatorElection, e+1, next)
	coord, now := roomEpoch(victim)
	require.Equal(t, next, coord, "the coordinator's handover was not taken")
	assert.Equal(t, e+1, now)
}

func TestACoordinatorThatYieldsSaysSoToItsMembers(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 3)
	holdTicks(t, m, nodes...)
	coord, next := nodes[0], nodes[2].id
	var said atomic.Int32
	m.mu.Lock()
	m.tap = func(from, to types.PeerID, _ transport.Kind, payload []byte) {
		if from != coord.id || to == from {
			return
		}
		env, err := signaling.DecodeSignal(m.nodes[to].peekSignal(from, payload))
		var peer types.PeerID
		if err == nil && env.Action == signaling.ActionCoordinatorElection && decodePayload(env.Payload, &peer) == nil && peer == next {
			said.Add(1)
		}
	}
	m.mu.Unlock()
	coord.cm.mu.Lock()
	coord.cm.yieldLocked(coord.cm.activeRoom, next, coord.cm.activeRoom.Epoch+1, coord.cm.now())
	coord.cm.unlockAndFlush()
	assert.Eventually(t, func() bool { return said.Load() > 0 }, testutil.Slow(2*time.Second), 5*time.Millisecond,
		"a coordinator that gave up the lead told its members nothing")
}

// splitAndHeal cuts the first big nodes of a room from the rest until each side leads itself, heals the line and
// waits for one room.
func splitAndHeal(t *testing.T, total, big int) ([]*testNode, types.PeerID) {
	t.Helper()
	m := newMesh()
	nodes, _ := newRoom(t, m, total)
	var cut atomic.Bool
	cut.Store(true)
	for _, a := range nodes[:big] {
		for _, b := range nodes[big:] {
			m.blockLink(a.id, b.id, nil, cut.Load)
			m.blockLink(b.id, a.id, nil, cut.Load)
		}
	}
	whole := func(side []*testNode) bool {
		dead := map[types.PeerID]bool{}
		for _, x := range nodes {
			dead[x.id] = true
		}
		for _, x := range side {
			delete(dead, x.id)
		}
		return roomConverged(side, dead)
	}
	require.Eventually(t, func() bool { return whole(nodes[:big]) && whole(nodes[big:]) },
		testutil.Slow(20*time.Second), 50*time.Millisecond, "the halves did not form: %v", dumpRoom(nodes, nil))
	cut.Store(false)
	require.Eventually(t, func() bool { return roomConverged(nodes, nil) },
		testutil.Slow(20*time.Second), 50*time.Millisecond, "one room again: %v", dumpRoom(nodes, nil))
	s, _ := nodes[0].cm.Snapshot()
	return nodes, s.Coordinator
}

func TestTheSmallerHalfComesOverToTheLarger(t *testing.T) {
	nodes, coord := splitAndHeal(t, 5, 3)
	assert.Equal(t, nodes[0].id, coord, "the larger half did not keep the call")
}

func TestEqualHalvesBecomeOneRoom(t *testing.T) {
	splitAndHeal(t, 4, 2)
}

// 7. A relay that loses only the flooded heartbeats makes no silence: the probe to the coordinator is answered, so
// no election starts and no claim is taken.
func TestLostFloodedHeartbeatsOpenNoDoorWhileTheCoordinatorAnswers(t *testing.T) {
	nodes, signers, m := signedRoom(t, 4)
	line := inLine(t, nodes[1], nodes)
	victim, claimant := nodes[line[1]], line[0]
	m.mu.Lock()
	m.dropTo = func(_, to types.PeerID, _ transport.Kind, payload []byte) bool {
		env, err := signaling.DecodeSignal(payload)
		return to == victim.id && err == nil && env.Action == signaling.ActionCoordinatorHeartbeat
	}
	m.mu.Unlock()
	_, epoch := roomEpoch(victim)
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		sendSigned(t, victim.cm, signers[claimant], nodes[claimant].id, signaling.ActionCoordinatorElection, epoch+1, nodes[claimant].id)
		coord, _ := roomEpoch(victim)
		require.Equal(t, nodes[0].id, coord, "the lead went while the coordinator answered probes")
	}
}

// 8. Only the coordinator the receiver follows hands the lead to somebody else.
func TestAHandoverFromAnotherMemberIsRefused(t *testing.T) {
	nodes, signers := callOf(t, 4)
	victim := nodes[1]
	silentFor(victim, time.Minute)
	_, e := roomEpoch(victim)
	sendSigned(t, victim.cm, signers[2], nodes[2].id, signaling.ActionCoordinatorElection, e+1, nodes[3].id)
	coord, now := roomEpoch(victim)
	assert.Equal(t, nodes[0].id, coord)
	assert.Equal(t, e, now)
}

// A handover is good once, and only as long as its coordinator said nothing later: any member holds a copy of it and
// could send it again once that coordinator leads anew.
func TestAHandoverTakenBeforeIsRefusedWhenItComesAgain(t *testing.T) {
	nodes, signers := callOf(t, 4)
	v := nodes[1]
	_, e := roomEpoch(v)
	env, err := signaling.EncodeSignedSignal(signers[0], signaling.ActionCoordinatorElection, "room-1", nodes[0].id, e+1, nodes[2].id)
	require.NoError(t, err)
	require.NoError(t, v.cm.handleIncomingSignaling(env, nodes[0].id))
	coord, _ := roomEpoch(v)
	require.Equal(t, nodes[2].id, coord)

	v.cm.mu.Lock()
	room := v.cm.activeRoom
	v.cm.setCoordinatorLocked(room, nodes[0].id, e+9, v.cm.now()) // it leads again
	room.joined = true
	clear(room.seen) // the memory of floods is long gone
	v.cm.unlockAndFlush()
	require.NoError(t, v.cm.handleIncomingSignaling(env, nodes[3].id))
	coord, now := roomEpoch(v)
	assert.Equal(t, nodes[0].id, coord, "a handover taken before was taken again")
	assert.Equal(t, e+9, now)
}

func TestAHandoverOlderThanTheCoordinatorsHeartbeatIsRefused(t *testing.T) {
	nodes, signers := callOf(t, 4)
	v := nodes[1]
	_, e := roomEpoch(v)
	old, err := signaling.EncodeSignedSignal(signers[0], signaling.ActionCoordinatorElection, "room-1", nodes[0].id, e+1, nodes[2].id)
	require.NoError(t, err)
	time.Sleep(5 * time.Millisecond) // the stamps are in milliseconds
	sendSigned(t, v.cm, signers[0], nodes[0].id, signaling.ActionCoordinatorHeartbeat, e,
		signaling.CoordinatorHeartbeatPayload{Coordinator: nodes[0].id, Epoch: e, Members: 4})
	require.NoError(t, v.cm.handleIncomingSignaling(old, nodes[3].id))
	coord, now := roomEpoch(v)
	assert.Equal(t, nodes[0].id, coord, "a handover the coordinator spoke after took the member away")
	assert.Equal(t, e, now)
}

// In a call with a door a handover names only an account the group log lets speak.
func TestDoorHandoverToAnAccountTheLogDropsIsRefused(t *testing.T) {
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
	holdTicks(t, m, nodes...)
	hand := func(e uint64) types.PeerID {
		env, err := signaling.EncodeSignedSignal(starter.cm.signer, signaling.ActionCoordinatorElection, h.callID, starter.id, e, b.id)
		require.NoError(t, err)
		require.NoError(t, a.cm.handleIncomingSignaling(env, starter.id))
		coord, _ := roomEpoch(a)
		return coord
	}
	_, epoch := roomEpoch(a)
	h.log.mu.Lock()
	delete(h.log.members, bacc.node)
	h.log.mu.Unlock()
	assert.Equal(t, starter.id, hand(epoch+1), "a handover named an account the log dropped")
	h.log.mu.Lock()
	h.log.members[bacc.node] = true
	h.log.mu.Unlock()
	time.Sleep(5 * time.Millisecond)
	assert.Equal(t, b.id, hand(epoch+2), "a handover to a seated member was refused")
}

// A member the coordinator hears is in no other half, however many it lost earlier: two of four timed out and never
// came back, and the one left claims the lead with a made-up half.
func TestAMemberTheCoordinatorHearsClaimsNoHalf(t *testing.T) {
	for _, how := range []signaling.SignalAction{signaling.ActionCoordinatorHeartbeat, signaling.ActionRoomSync, signaling.ActionTreeManifest} {
		t.Run(string(how), func(t *testing.T) {
			nodes, signers := callOf(t, 4)
			c, id := nodes[0], nodes[1].id
			c.cm.mu.Lock()
			c.cm.removeMemberLocked(c.cm.activeRoom, nodes[2].id, "timeout")
			c.cm.removeMemberLocked(c.cm.activeRoom, nodes[3].id, "timeout")
			c.cm.unlockAndFlush()
			_, e := roomEpoch(c)
			profiles := []tree.PeerNodeProfile{{PeerID: id, UploadKbps: 40000}, {PeerID: nodes[2].id}, {PeerID: nodes[3].id}, {PeerID: c.id}}
			var payload any = signaling.CoordinatorHeartbeatPayload{Coordinator: id, Epoch: e + 1, Members: 1000}
			if how != signaling.ActionCoordinatorHeartbeat {
				mf := tree.BuildVoiceTopology("room-1", e+1, id, profiles)
				payload = mf
				if how == signaling.ActionRoomSync {
					payload = signaling.RoomSyncPayload{Voice: mf}
				}
			}
			sendSigned(t, c.cm, signers[1], id, how, e+1, payload)
			coord, now := roomEpoch(c)
			assert.Equal(t, c.id, coord, "a member the coordinator hears took the lead")
			assert.Equal(t, e, now)
		})
	}
}
