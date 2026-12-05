package call

import (
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/internal/calllog"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// Who may take the lead of a call from the coordinator a node follows (SEC-CALL-3). A signature says who claims
// it, not that the claimant may have it, and the epoch and the size of its half are the claimant's own word.

// lateStandby is the place in line of everybody from the fourth standby on, and of whoever is not in it.
const lateStandby = 3

// maySucceedLocked says whether a member may take claimant for its coordinator now: its own coordinator has been
// silent for half the wait of the watchdog, and one more electionWait for each place of claimant among the
// standbys. A delay and not a refusal: a claimant repeats its heartbeat, so manifests that differ do not stall
// the call. The coordinator that left is silent at once (its pulse is cleared). A node that was never admitted
// has no coordinator to keep.
func (m *CallManager) maySucceedLocked(room *ActiveRoomState, claimant types.PeerID, now time.Time) bool {
	if claimant == room.Coordinator || !room.everJoined || m.unsignedStageLocked(room, claimant) {
		return true
	}
	place := lateStandby
	if mf := room.VoiceManifest; mf != nil {
		if i := slices.Index(mf.StandbyCoordinators, claimant); i >= 0 {
			place = min(i, lateStandby)
		}
	}
	wait := m.waitLocked(room.Coordinator, coordinatorTimeout, relayCoordinatorTimeout)/2 +
		time.Duration(place)*m.waitLocked(claimant, electionWait, relayElectionWait)
	return now.Sub(room.LastCoordPulse) >= wait
}

// unsignedStageLocked: a stage whose coordinator names no signer, claimed by a member that can sign
// (stage.md §6.3). That coordinator is heard and still of no use.
func (m *CallManager) unsignedStageLocked(room *ActiveRoomState, claimant types.PeerID) bool {
	if !m.signedOnly || room.keyEpoch == 0 {
		return false
	}
	if _, can := room.memberSK[claimant]; !can {
		return false
	}
	if room.IsCoordinator {
		return m.signPublicLocked(room) == nil
	}
	_, signs := room.keySigners[room.Coordinator]
	return !signs
}

// lostLocked counts the members this coordinator knows of and does not hear: only they can make up a half that
// was cut off from it.
func (m *CallManager) lostLocked(room *ActiveRoomState) int {
	lost := map[types.PeerID]bool{}
	for p := range room.timedOut {
		lost[p] = true
	}
	for p := range room.takenOver {
		lost[p] = true
	}
	if f := room.formerCoordinator; f != (types.PeerID{}) {
		lost[f] = true
	}
	for p := range room.ConnectedPeers {
		delete(lost, p)
	}
	delete(lost, m.selfID)
	return len(lost)
}

// halfLocked judges the claim of another coordinator on a coordinator that has members: the claimant's half is
// at most as large as the members lost here, whatever it says it leads, and nothing while the claimant itself is
// still a member here: it is cut off from nobody until it is dropped for silence, and it repeats its claim. The
// half takes the lead if it is the larger one, or on equal halves by epoch and ID.
func (m *CallManager) halfLocked(room *ActiveRoomState, claimant types.PeerID, epoch uint64, said int) bool {
	if m.unsignedStageLocked(room, claimant) {
		return m.authorityLocked(room, claimant, epoch)
	}
	half := min(said, m.lostLocked(room))
	if _, heard := room.ConnectedPeers[claimant]; heard {
		half = 0
	}
	switch ours := len(room.ConnectedPeers); {
	case half > ours:
		return true
	case half == ours:
		return m.authorityLocked(room, claimant, epoch)
	}
	return false
}

// takesClaimLocked says whether a claim of the lead by claimant at epoch, saying it leads said members (0: it says
// nothing of that), replaces our coordinator, and if not, why. A coordinator alone in its room has nobody to lose
// and judges by authority, as the rooms of two lone halves do.
func (m *CallManager) takesClaimLocked(room *ActiveRoomState, claimant types.PeerID, epoch uint64, said int, now time.Time) (string, bool) {
	if room.IsCoordinator && !m.aloneLocked(room) {
		if !m.halfLocked(room, claimant, epoch, said) {
			return "we hear more of the call than the claimant can have", false
		}
		return "", true
	}
	if !room.IsCoordinator && !m.maySucceedLocked(room, claimant, now) {
		return "our coordinator is still heard", false
	}
	if !m.authorityLocked(room, claimant, epoch) {
		return "stale epoch", false
	}
	return "", true
}

// handOverLocked tells the members of a coordinator that gives up the lead whom to follow, while it is still
// their coordinator: they would not take the claim of anybody else while they hear it.
func (m *CallManager) handOverLocked(room *ActiveRoomState, leader types.PeerID, epoch uint64) {
	if m.aloneLocked(room) {
		return
	}
	ours := room.Epoch
	room.Epoch = epoch // the envelope names the epoch of the coordinator they go to
	m.floodLocked(room, signaling.ActionCoordinatorElection, leader)
	room.Epoch = ours
}

// spokeLocked notes a signal of the lead taken from the coordinator this node follows. The times it stamps are
// compared with its own only.
func spokeLocked(room *ActiveRoomState, env *signaling.CallSignalEnvelope) {
	if env.Sender != room.Coordinator {
		return
	}
	if room.leadSpoke == nil {
		room.leadSpoke = map[types.PeerID]int64{}
	}
	room.leadSpoke[env.Sender] = max(room.leadSpoke[env.Sender], env.Timestamp)
}

// handedOverLocked takes the handover of the coordinator this node follows: an election it announces that
// somebody else won. The member goes there and asks to be taken in.
func (m *CallManager) handedOverLocked(room *ActiveRoomState, env *signaling.CallSignalEnvelope, leader types.PeerID, now time.Time) bool {
	if env.Sender != room.Coordinator || room.IsCoordinator {
		return m.rejectLocked(room, env, "election not announced by its winner or our coordinator", true)
	}
	// a handover is good once, and not after its coordinator spoke again as the coordinator
	key := floodKey{env.Sender, env.MsgID}
	if room.handovers[key] || env.Timestamp < room.leadSpoke[env.Sender] {
		return m.rejectLocked(room, env, "an old handover", false)
	}
	if leader == (types.PeerID{}) || room.banned[leader] || !m.logLetsLeadLocked(room, leader) {
		return m.rejectLocked(room, env, "handover to outside the call", true)
	}
	if room.joined && env.Epoch > room.Epoch && env.Epoch-room.Epoch > maxEpochLead {
		return m.rejectLocked(room, env, "epoch too far ahead", true)
	}
	if leader == m.selfID {
		return true // we are named: the heartbeat of the coordinator it comes from has told us already
	}
	if room.handovers == nil {
		room.handovers = map[floodKey]bool{}
	}
	room.handovers[key] = true
	m.logger.Info("The coordinator handed the call over", "call_id", calllog.Call(room.CallID), "from", calllog.Peer(env.Sender), "to", calllog.Peer(leader))
	room.Epoch = env.Epoch // the new coordinator's, as when a coordinator yields
	m.setCoordinatorLocked(room, leader, env.Epoch, now)
	room.joined, room.waitingSince = false, now // it does not know us yet
	m.sendJoinLocked(room, now)
	return true
}
