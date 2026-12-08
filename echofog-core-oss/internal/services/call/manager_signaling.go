package call

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"log/slog"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/door"
	"github.com/echofog/echofog-core/internal/services/call/internal/calllog"
	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// ---------------------------------------------------------------------------------------------
// Inbound frames

func (m *CallManager) handleIncomingSignaling(payload []byte, from types.PeerID) error {
	if isSealedSignal(payload) {
		m.mu.Lock()
		inner, err := m.openSignalLocked(m.activeRoom, from, payload)
		m.mu.Unlock()
		if err != nil {
			return err
		}
		payload = inner // the envelope its originator signed, as if it had come plain
	}
	env, err := signaling.DecodeSignal(payload)
	if err != nil {
		return err
	}
	if m.signer != nil && !m.plainSignals {
		if err := env.Verify(); err != nil {
			return fmt.Errorf("%s from %s: %w", env.Action, calllog.Peer(env.Sender), err)
		}
	}
	// On the call/2 path plainSignals is set (app.NewCalls): the session authenticated the envelope,
	// so the v1 signature is absent by design. The sender is still checked against it below: a
	// hop-local signal must name the session's device, a flooded one carries its origin's signature
	// on call/2 (services.md 9.1, ЗВ-1). A v1 manager leaves plainSignals off and verifies as before.
	flooded := signaling.IsFlooded(env.Action)
	if !flooded && from != env.Sender {
		return fmt.Errorf("%s claims sender %s: %w", env.Action, calllog.Peer(env.Sender), ErrSpoofedSender)
	}

	m.mu.Lock()
	room := m.activeRoom
	if room == nil || room.CallID != env.CallID || env.Sender == m.selfID {
		m.mu.Unlock()
		switch {
		case room == nil:
			// common for a moment after leaving: the room has not noticed yet
			m.debugOnce("noroom:"+from.String(), "Ignored call signal while not in a call",
				"action", env.Action, "from", calllog.Peer(from), "call_id", calllog.Call(env.CallID))
		case env.Sender != m.selfID:
			m.debugOnce("othercall:"+from.String(), "Ignored call signal for another call",
				"action", env.Action, "from", calllog.Peer(from), "call_id", calllog.Call(env.CallID))
		}
		return nil
	}

	if room.cut[env.Sender] && env.Action != signaling.ActionLeave {
		m.debugOnce("cut:"+env.Sender.String(), "Ignored call signal of one who is out of the group",
			"action", env.Action, "from", calllog.Peer(env.Sender))
		m.mu.Unlock()
		return nil
	}

	if flooded {
		key := floodKey{env.Sender, env.MsgID}
		if _, dup := room.seen[key]; dup {
			m.mu.Unlock()
			return nil
		}
		room.seen[key] = m.now()
		if m.applyFloodLocked(room, env, from) {
			for _, n := range room.Dispatcher.VoiceNeighbors() {
				if n != from && n != env.Sender {
					m.sendRawLocked(room, n, env.Action, payload)
				}
			}
		}
	} else {
		m.applyUnicastLocked(room, env)
	}
	m.unlockAndFlush()
	return nil
}

// rejectLocked logs a signal that was dropped and returns false. warn marks signals that should
// never happen between honest, up to date peers (malformed or forged); the rest are usually stale
// messages crossing a failover and go to Debug.
func (m *CallManager) rejectLocked(room *ActiveRoomState, env *signaling.CallSignalEnvelope, reason string, warn bool) bool {
	level := slog.LevelDebug
	if warn {
		level = slog.LevelWarn
	}
	m.lim.Log(m.logger, level, "reject:"+string(env.Action)+":"+reason+":"+env.Sender.String(), "Rejected call signal",
		"action", env.Action, "reason", reason, "sender", calllog.Peer(env.Sender), "epoch", env.Epoch,
		"our_epoch", room.Epoch, "coordinator", calllog.Peer(room.Coordinator))
	return false
}

// authorityLocked decides whether a coordinator claim (sender at epoch) supersedes ours.
// Higher epoch wins; on a tie between two coordinators the lower peer ID wins, so a split
// brain converges to one coordinator.
func (m *CallManager) authorityLocked(room *ActiveRoomState, sender types.PeerID, epoch uint64) bool {
	if sender == room.Coordinator {
		return epoch >= room.Epoch
	}
	if epoch != room.Epoch {
		return epoch > room.Epoch
	}
	return bytes.Compare(sender[:], room.Coordinator[:]) < 0
}

// knownInCallLocked reports whether the call knows id as one of its participants: the coordinator
// (present or the one before), a connected member, or a member or standby the voice tree names,
// and not banned from the call. Only such a peer may claim the call's lead: a signature proves who
// sent a claim, not that they belong to the call, and anyone who learnt the call's ID could
// otherwise announce a higher epoch and take the tree over.
func (m *CallManager) knownInCallLocked(room *ActiveRoomState, id types.PeerID) bool {
	if room.banned[id] {
		return false
	}
	if id == room.Coordinator || (id == room.formerCoordinator && id != (types.PeerID{})) {
		return true
	}
	if _, ok := room.ConnectedPeers[id]; ok {
		return true
	}
	if _, ok := room.timedOut[id]; ok {
		// a member lost to a timeout or a silent parent is not a stranger: it may come back, and
		// a claim of its own is one a half we kept must answer
		return true
	}
	if mf := room.VoiceManifest; mf != nil {
		if id == mf.Coordinator {
			return true
		}
		for _, s := range mf.StandbyCoordinators {
			if s == id {
				return true
			}
		}
		if _, ok := mf.ParentMap[id]; ok {
			return true
		}
	}
	return false
}

// maxEpochLead bounds how far ahead of ours a claim of the lead (room_sync, election, tree manifest, heartbeat) from
// another coordinator may put the epoch.
// Every rebuild of the voice tree (a join, a leave, a timeout, a takeover) adds one; a half cut off
// from the call does not run up a thousand of them before the halves meet again.
const maxEpochLead = 1024

// mayLeadLocked says whether id may hand this node the call's state as its coordinator: a peer the
// call knows (knownInCallLocked) and, in a call with a door whose group log this node holds, a member
// of the group that may speak in the room by that log.
func (m *CallManager) mayLeadLocked(room *ActiveRoomState, id types.PeerID) bool {
	if !m.knownInCallLocked(room, id) {
		return false
	}
	// one who is out of the group claims nothing, also towards a node that was not told to read it again
	if id != room.Coordinator && m.goneLocked(room, id) {
		return false
	}
	// the coordinator we follow is not judged again by a log replica that may lag behind its seats
	return id == room.Coordinator || m.logLetsLeadLocked(room, id)
}

// logLetsLeadLocked says whether the group log of a call with a door, if this node holds it, lets id speak.
func (m *CallManager) logLetsLeadLocked(room *ActiveRoomState, id types.PeerID) bool {
	if !isDoorCall(room) || m.doors.env == nil {
		return true
	}
	cfg, ok := m.doors.env.Door(room.CallID)
	if !ok || cfg.CallID != room.CallID || cfg.Log == nil || !cfg.Log.HasLog() {
		return true // no log here to judge by: the call's own record above is what this node has
	}
	node, ok := m.doors.env.NodeOf(id)
	return ok && cfg.Log.Member(door.Node(node))
}

// tooFarAheadLocked says whether a claim of the lead by sender at epoch would move a joined member's epoch more than
// maxEpochLead ahead: one signal must not put the epoch out of everyone's reach, or the lead would be the sender's for
// good, whatever the others do afterwards. Our own coordinator is not bounded (a replica far behind catches up), nor a
// node not admitted yet (it starts at epoch 0).
func (m *CallManager) tooFarAheadLocked(room *ActiveRoomState, sender types.PeerID, epoch uint64) bool {
	return sender != room.Coordinator && room.joined && epoch > room.Epoch && epoch-room.Epoch > maxEpochLead
}

func (m *CallManager) applyFloodLocked(room *ActiveRoomState, env *signaling.CallSignalEnvelope, from types.PeerID) bool {
	now := m.now()
	switch env.Action {
	case signaling.ActionTreeManifest:
		var manifest tree.TreeManifest
		if decodePayload(env.Payload, &manifest) != nil {
			return m.rejectLocked(room, env, "malformed", true)
		}
		if manifest.Coordinator != env.Sender || manifest.CallID != room.CallID {
			return m.rejectLocked(room, env, "manifest not signed by its coordinator", true)
		}
		if !m.mayLeadLocked(room, env.Sender) {
			return m.rejectLocked(room, env, "manifest from outside the call", true)
		}
		if m.tooFarAheadLocked(room, env.Sender, manifest.Epoch) {
			return m.rejectLocked(room, env, "epoch too far ahead", true)
		}
		if why, ok := m.takesClaimLocked(room, env.Sender, manifest.Epoch, len(manifest.Profiles), now); !ok {
			return m.rejectLocked(room, env, why, false)
		}
		m.applyVoiceManifestLocked(room, &manifest, now)
		spokeLocked(room, env)
		return true

	case signaling.ActionCoordinatorHeartbeat:
		if env.Sender != room.Coordinator {
			if m.tooFarAheadLocked(room, env.Sender, env.Epoch) {
				return m.rejectLocked(room, env, "epoch too far ahead", true)
			}
			known := m.mayLeadLocked(room, env.Sender)
			if !known {
				// a flooded claim our own coordinator forwarded to us is one it took: the half
				// it joined is the call, and this is how its members learn where it went.
				vouched := from == room.Coordinator && m.knownInCallLocked(room, from)
				if !vouched {
					return m.rejectLocked(room, env, "heartbeat from outside the call", true)
				}
			}
			var other signaling.CoordinatorHeartbeatPayload
			read := decodePayload(env.Payload, &other) == nil
			switch {
			case room.IsCoordinator && !m.aloneLocked(room):
				// we have members: the sender's half is only as large as what we lost
				if !m.halfLocked(room, env.Sender, env.Epoch, other.Members) {
					if read && other.Members > 0 {
						// answer with our own heartbeat, which reaches the half it leads: floods do not
						// cross a split, but this one is sent to the claimant directly
						m.sendLocked(room, env.Sender, signaling.ActionCoordinatorHeartbeat, m.coordinatorHeartbeatLocked(room))
					}
					return m.rejectLocked(room, env, "a half no larger than what we lost yields to us", false)
				}
				m.yieldLocked(room, env.Sender, env.Epoch, now)
			case !room.IsCoordinator && !m.maySucceedLocked(room, env.Sender, now):
				return m.rejectLocked(room, env, "our coordinator is still heard", false)
			case m.aloneLocked(room) && other.Members == 1 && !m.authorityLocked(room, env.Sender, env.Epoch):
				// two coordinators, each alone (a blackout split the call): the one with the
				// higher epoch, or the lower ID on a tie, keeps it; that one is us, and the other
				// joins us when it hears our heartbeat
				return m.rejectLocked(room, env, "another lone coordinator yields to us", false)
			case m.aloneLocked(room):
				// we took over while cut off and nobody followed: the sender has the call
				m.yieldLocked(room, env.Sender, env.Epoch, now)
			case read && other.Members > 0 && other.Members < len(room.ConnectedPeers):
				// an election ran on a node cut off from the call: its half is smaller than the
				// one we kept. The smaller half yields; taking its claim would make the two
				// halves swap the lead and the call would not become one room again.
				return m.rejectLocked(room, env, "a smaller half yields to us", false)
			case read && other.Members > len(room.ConnectedPeers):
				// the sender kept strictly more members: its half is the call, ours is the
				// splinter, whatever the epochs.
				m.setCoordinatorLocked(room, env.Sender, env.Epoch, now)
			case !m.authorityLocked(room, env.Sender, env.Epoch):
				return m.rejectLocked(room, env, "heartbeat from a superseded coordinator", false)
			default:
				m.setCoordinatorLocked(room, env.Sender, env.Epoch, now)
			}
		}
		room.LastCoordPulse = now
		spokeLocked(room, env)
		if from == m.upstreamLocked(room) {
			room.LastTreePulse = now
		}
		var hb signaling.CoordinatorHeartbeatPayload
		if decodePayload(env.Payload, &hb) == nil {
			if env.Sender == room.Coordinator && !room.IsCoordinator {
				m.judgeStreamsLocked(room, env.Sender, hb, now)
			}
			if m.replicaStaleLocked(room, hb) && now.Sub(room.lastSyncReq) >= syncRequestInterval {
				room.lastSyncReq = now
				m.sendLocked(room, room.Coordinator, signaling.ActionSyncRequest, nil)
			}
		}
		return true

	case signaling.ActionCoordinatorElection:
		var leader types.PeerID
		if decodePayload(env.Payload, &leader) != nil {
			return m.rejectLocked(room, env, "malformed", true)
		}
		if leader != env.Sender {
			return m.handedOverLocked(room, env, leader, now)
		}
		if !m.mayLeadLocked(room, leader) {
			return m.rejectLocked(room, env, "election won outside the call", true)
		}
		if m.tooFarAheadLocked(room, leader, env.Epoch) {
			return m.rejectLocked(room, env, "epoch too far ahead", true)
		}
		// an election says nothing of the half behind it: a coordinator with members waits for the heartbeat
		if why, ok := m.takesClaimLocked(room, leader, env.Epoch, 0, now); !ok {
			return m.rejectLocked(room, env, why, false)
		}
		m.setCoordinatorLocked(room, leader, env.Epoch, now)
		spokeLocked(room, env)
		return true

	case signaling.ActionStreamAnnounce:
		var ann signaling.StreamAnnouncePayload
		if env.Sender != room.Coordinator {
			return m.rejectLocked(room, env, "not from the coordinator", false)
		}
		if decodePayload(env.Payload, &ann) != nil {
			return m.rejectLocked(room, env, "malformed", true)
		}
		if m.stageDeniesLocked(ann.Broadcaster) {
			return true // a stream of a listener in a stage is not taken by any member
		}
		if _, known := room.announces[ann.StreamID]; !known {
			m.logger.Info("Stream announced", "stream", ann.StreamID, "broadcaster", calllog.Peer(ann.Broadcaster),
				"media", ann.MediaType, "quality", ann.QualityID, "kbps", ann.BitrateKbps)
		}
		if !m.keepAnnounceLocked(room, ann) {
			return false // past the bound: neither kept nor passed on
		}
		m.confirmStreamLocked(room, ann.StreamID)
		room.Dispatcher.OpenStream(ann.StreamID) // flooded by the coordinator: the ID is in use again
		m.notifyAnnounceLocked(ann)
		return true

	case signaling.ActionStreamTreeUpdate:
		var sm tree.StreamManifest
		if env.Sender != room.Coordinator {
			return m.rejectLocked(room, env, "not from the coordinator", false)
		}
		if decodePayload(env.Payload, &sm) != nil {
			return m.rejectLocked(room, env, "malformed", true)
		}
		m.applyStreamManifestLocked(room, &sm)
		return true

	case signaling.ActionDoorManifest:
		if env.Sender != room.Coordinator {
			return m.rejectLocked(room, env, "not from the coordinator", false)
		}
		return m.doorTakeManifestLocked(room, env)

	case signaling.ActionStreamClose:
		var streamID string
		if env.Sender != room.Coordinator {
			return m.rejectLocked(room, env, "not from the coordinator", false)
		}
		if decodePayload(env.Payload, &streamID) != nil {
			return m.rejectLocked(room, env, "malformed", true)
		}
		m.closeStreamLocalLocked(room, streamID)
		return true

	case signaling.ActionVADState:
		if _, member := room.ConnectedPeers[env.Sender]; !member {
			return m.rejectLocked(room, env, "speaker is not a member of the call", true)
		}
		var vad signaling.VADPayload
		if decodePayload(env.Payload, &vad) != nil || vad.Speaker != env.Sender {
			return m.rejectLocked(room, env, "malformed or about another speaker", true)
		}
		if cb := m.OnActiveSpeaker; cb != nil {
			m.later(func() { cb(vad.Speaker, vad.Speaking, vad.AudioDb) })
		}
		return true
	}
	return m.rejectLocked(room, env, "unknown flooded action", false)
}

// memberOnly lists the unicast actions that change what everyone in the call sees: only a
// connected member may send them (a keyframe request makes the broadcaster cut an IDR and uses up the interval the
// members' requests are merged in). Their payload names the sender as its subject, so the spoof
// check says the envelope came from that device, not that the device is in the call. A nack and a stream_feedback are
// dropped further on unless they come from our child on the stream; the gate drops a stranger's before it touches the
// room at all (a nack's key in room.seen).
func memberOnly(a signaling.SignalAction) bool {
	switch a {
	case signaling.ActionParentLost, signaling.ActionStreamRegister, signaling.ActionStreamUnregister,
		signaling.ActionStreamSubscribe, signaling.ActionStreamUnsub, signaling.ActionStreamReparent,
		signaling.ActionPing, signaling.ActionKeyframeRequest, signaling.ActionNack, signaling.ActionStreamFeedback,
		signaling.ActionRefInvalidate:
		return true
	}
	return false
}

func (m *CallManager) applyUnicastLocked(room *ActiveRoomState, env *signaling.CallSignalEnvelope) {
	now := m.now()
	sender := env.Sender
	if memberOnly(env.Action) {
		if _, member := room.ConnectedPeers[sender]; !member {
			// A signature proves the device sent it, not that it is in this call: a former member
			// or an invite holder with a session and the call ID must not restructure the tree.
			m.rejectLocked(room, env, "sender is not a member of the call", true)
			return
		}
	}
	m.doorLearnCoordinatorLocked(room, sender, env.Action)
	switch env.Action {
	case signaling.ActionJoin, signaling.ActionMemberHeartbeat:
		if !room.IsCoordinator {
			// a member that still thinks we lead (or an election candidate): it retries elsewhere
			m.rejectLocked(room, env, "not the coordinator", false)
			return
		}
		var jp signaling.JoinPayload
		if decodePayload(env.Payload, &jp) != nil {
			m.rejectLocked(room, env, "malformed", true)
			return
		}
		if _, member := room.ConnectedPeers[sender]; member && env.Action == signaling.ActionMemberHeartbeat {
			room.memberSeen[sender] = now
			m.noteBackdropLocked(room, sender, jp.Profile.Backdrop)
			m.noteKXLocked(room, sender, jp.KX, jp.SK, now)
			return
		}
		if room.banned[sender] {
			m.rejectLocked(room, env, "banned", true)
			return
		}
		if !m.gateAllowsLocked(room, sender) {
			m.rejectLocked(room, env, "not a member", true)
			return
		}
		if !m.doorAdmitLocked(room, env, jp) {
			return
		}
		if _, member := room.ConnectedPeers[sender]; !member && !isDoorCall(room) && len(room.ConnectedPeers) >= maxCallMembers {
			m.boundDropLocked("member", sender) // a call with a door is bounded by its seats (door.MaxSeats)
			return
		}
		m.noteKXLocked(room, sender, jp.KX, jp.SK, now)
		m.admitLocked(room, sender, jp.Profile, jp.JoinSalt, now)
		m.doorPublishLocked(room) // a call with a door tells its members who is seated

	case signaling.ActionDoorAsk:
		m.doorAskLocked(room, env)

	case signaling.ActionDoorChallenge:
		m.doorChallengeLocked(room, env)

	case signaling.ActionLeave:
		if room.IsCoordinator {
			if _, member := room.ConnectedPeers[sender]; member {
				m.removeMemberLocked(room, sender, "left")
			}
		} else if sender == room.Coordinator {
			m.logger.Info("Call coordinator left, electing a new one", "coordinator", calllog.Peer(sender))
			room.LastCoordPulse = time.Time{} // coordinator left: elect right away
			room.suspects[sender] = true
		}

	case signaling.ActionParentLost:
		var parent types.PeerID
		if !room.IsCoordinator || decodePayload(env.Payload, &parent) != nil || parent == m.selfID {
			return
		}
		if _, ok := room.memberSeen[parent]; ok {
			// confirmed on the next ticks once the parent's own heartbeats stop too
			if _, already := room.reportedLost[parent]; !already {
				m.treeLog.Info("Member reported its voice parent silent", "reporter", calllog.Peer(sender), "parent", calllog.Peer(parent))
				room.reportedLost[parent] = now
			}
		}

	case signaling.ActionStreamRegister:
		var ann signaling.StreamAnnouncePayload
		if !room.IsCoordinator {
			m.rejectLocked(room, env, "not the coordinator", false)
		} else if decodePayload(env.Payload, &ann) != nil || ann.Broadcaster != sender {
			m.rejectLocked(room, env, "malformed or for another broadcaster", true)
		} else {
			m.registerStreamLocked(room, ann)
		}

	case signaling.ActionStreamUnregister:
		var streamID string
		if !room.IsCoordinator {
			m.rejectLocked(room, env, "not the coordinator", false)
		} else if decodePayload(env.Payload, &streamID) != nil {
			m.rejectLocked(room, env, "malformed", true)
		} else {
			m.unregisterStreamLocked(room, streamID, sender)
		}

	case signaling.ActionStreamSubscribe:
		var sub signaling.StreamSubscribePayload
		if !room.IsCoordinator {
			m.rejectLocked(room, env, "not the coordinator", false)
		} else if decodePayload(env.Payload, &sub) != nil || sub.Subscriber != sender {
			m.rejectLocked(room, env, "malformed or for another subscriber", true)
		} else {
			m.subscribeLocked(room, sub)
		}

	case signaling.ActionStreamUnsub:
		var streamID string
		if !room.IsCoordinator {
			m.rejectLocked(room, env, "not the coordinator", false)
		} else if decodePayload(env.Payload, &streamID) != nil {
			m.rejectLocked(room, env, "malformed", true)
		} else {
			m.unsubscribeLocked(room, streamID, sender)
		}

	case signaling.ActionPing:
		// Only a coordinator answers a liveness probe. A node that led the call and then joined
		// another half kept answering its old members' pings, so they never saw the coordinator
		// go quiet and stayed behind at the old epoch.
		if room.IsCoordinator {
			m.sendLocked(room, sender, signaling.ActionPong, nil)
		}

	case signaling.ActionStreamReparent:
		var rp signaling.ReparentPayload
		if !room.IsCoordinator {
			m.rejectLocked(room, env, "not the coordinator", false)
		} else if decodePayload(env.Payload, &rp) != nil {
			m.rejectLocked(room, env, "malformed", true)
		} else {
			m.reparentLocked(room, sender, rp, now)
		}

	case signaling.ActionStreamWeak:
		var wp signaling.StreamWeakPayload
		if !room.IsCoordinator {
			m.rejectLocked(room, env, "not the coordinator", false)
		} else if decodePayload(env.Payload, &wp) != nil || len(wp.Weak) > signaling.MaxFeedbackReports {
			m.rejectLocked(room, env, "malformed", true)
		} else {
			m.weakLocked(room, sender, wp)
		}

	case signaling.ActionReport:
		var rp signaling.ReportPayload
		if !room.IsCoordinator {
			m.rejectLocked(room, env, "not the coordinator", false)
		} else if decodePayload(env.Payload, &rp) != nil {
			m.rejectLocked(room, env, "malformed", true)
		} else {
			m.reportLocked(room, sender, rp, now)
		}

	case signaling.ActionKicked:
		if sender != room.Coordinator {
			m.rejectLocked(room, env, "not from the coordinator", true)
		} else {
			var reason string
			_ = decodePayload(env.Payload, &reason) // the reason is only for the log and the UI
			m.logger.Warn("Removed from call by the room", "call_id", calllog.Call(room.CallID), "reason", reason)
			m.emit("call:kicked", map[string]any{"call_id": room.CallID, "reason": reason})
			cb := m.OnKicked
			m.later(func() {
				go func() { _ = m.LeaveRoom() }()
				if cb != nil {
					cb(reason)
				}
			})
		}

	case signaling.ActionSyncRequest:
		if _, member := room.ConnectedPeers[sender]; room.IsCoordinator && member {
			m.sendRoomSyncLocked(room, sender)
		}

	case signaling.ActionPong:
		if sender == room.Coordinator {
			room.LastCoordPulse = now
		}

	case signaling.ActionRoomSync:
		var rs signaling.RoomSyncPayload
		if decodePayload(env.Payload, &rs) != nil || rs.Voice == nil || rs.Voice.Coordinator != sender {
			m.rejectLocked(room, env, "malformed or not from its coordinator", true)
			return
		}
		// A room_sync names its sender the coordinator. A signature proves who sent it, not that the
		// sender belongs to the call: whoever learnt the call's ID (an invite holder that never joined,
		// a member that left) must not take the lead with a higher epoch (SEC-CALL-2). The membership
		// check comes before the epochs, so the lone half below still takes its own coordinator back.
		if !m.mayLeadLocked(room, sender) {
			m.rejectLocked(room, env, "room sync from outside the call", true)
			return
		}
		if m.tooFarAheadLocked(room, sender, rs.Voice.Epoch) {
			m.rejectLocked(room, env, "epoch too far ahead", true)
			return
		}
		if why, ok := m.takesClaimLocked(room, sender, rs.Voice.Epoch, len(rs.Voice.Profiles), m.now()); !ok {
			// A coordinator cut off with nobody left counted its members down on its own, so it
			// comes back at a higher epoch. The half that kept the others is the call: the lone
			// half takes its sync even at the older epoch, as it yields to a live heartbeat.
			if !m.aloneLocked(room) || !m.knownInCallLocked(room, sender) || len(rs.Voice.Profiles) <= len(room.ConnectedPeers) {
				m.rejectLocked(room, env, why, false)
				return
			}
		}
		m.logger.Debug("Applying room sync", "coordinator", calllog.Peer(sender), "epoch", rs.Voice.Epoch, "streams", len(rs.Streams))
		// a member not admitted yet takes it even at our epoch: one that yielded a room it led
		// alone took the coordinator's epoch, and would otherwise keep its own manifest forever
		if rs.Voice.Epoch > room.Epoch || rs.Voice.Coordinator != room.Coordinator || room.VoiceManifest == nil || !room.joined {
			m.applyVoiceManifestLocked(room, rs.Voice, now)
		}
		spokeLocked(room, env)
		// A sync adds and moves streams on; it ends none: it may be older than a stream (streamsync.go).
		// Nor does it bring back one that ended here: only what the coordinator floods does that, as
		// the floods and the close of a stream keep their order and a sync does not.
		for _, sm := range rs.Streams {
			if sm != nil && !room.Dispatcher.StreamEnded(sm.StreamID) {
				m.applyStreamManifestLocked(room, sm)
			}
		}
		for _, ann := range rs.Announces {
			if room.Dispatcher.StreamEnded(ann.StreamID) {
				continue
			}
			if _, known := room.announces[ann.StreamID]; !known && m.keepAnnounceLocked(room, ann) {
				m.notifyAnnounceLocked(ann)
			}
		}

	case signaling.ActionAdopt:
		if _, member := room.ConnectedPeers[sender]; member {
			m.treeLog.Info("Adopting a voice child whose parent went silent", "child", calllog.Peer(sender))
			room.Dispatcher.Adopt(sender)
			m.ensureConnectedLocked(sender)
		} else {
			m.rejectLocked(room, env, "not a member", false)
		}

	case signaling.ActionNack:
		var np signaling.NackPayload
		key := floodKey{env.Sender, env.MsgID}
		if _, dup := room.seen[key]; dup {
			break // the copy that went the other way (datagram or stream) came first
		}
		room.seen[key] = now
		if decodePayload(env.Payload, &np) != nil {
			m.rejectLocked(room, env, "malformed", true)
		} else if up := room.Dispatcher.ServeNack(sender, np.StreamID, np.Lost); len(up) > 0 {
			m.nackUpstreamLocked(room, np.StreamID, up)
		}

	case signaling.ActionRefInvalidate:
		var rp signaling.RefInvalidatePayload
		key := floodKey{env.Sender, env.MsgID}
		if _, dup := room.seen[key]; dup {
			break // as a nack: the copy that went the other way came first
		}
		room.seen[key] = now
		if decodePayload(env.Payload, &rp) != nil || rp.StreamID == "" {
			m.rejectLocked(room, env, "malformed", true)
		} else {
			m.handleRefInvalidateLocked(room, sender, rp, now)
		}

	case signaling.ActionStreamFeedback:
		var fp signaling.StreamFeedbackPayload
		if decodePayload(env.Payload, &fp) != nil {
			m.rejectLocked(room, env, "malformed", true)
		} else {
			m.noteFeedbackLocked(room, sender, fp, now)
		}

	case signaling.ActionKeyframeRequest:
		var streamID string
		if decodePayload(env.Payload, &streamID) != nil {
			m.rejectLocked(room, env, "malformed", true)
		} else {
			m.handleKeyframeRequestLocked(room, sender, streamID, now)
		}

	case signaling.ActionMediaKey:
		var mk signaling.MediaKeyPayload
		if decodePayload(env.Payload, &mk) != nil {
			m.rejectLocked(room, env, "malformed", true)
			return
		}
		m.takeMediaKeyLocked(room, sender, mk, now)

	case signaling.ActionMediaKeyAck:
		var ack signaling.KeyAckPayload
		if decodePayload(env.Payload, &ack) != nil {
			m.rejectLocked(room, env, "malformed", true)
			return
		}
		if _, member := room.ConnectedPeers[sender]; !member {
			m.rejectLocked(room, env, "confirmation from outside the call", false)
			return
		}
		m.handleMediaKeyAckLocked(room, sender, ack.Epoch)

	default:
		// a newer peer may speak actions this build does not know
		m.rejectLocked(room, env, "unknown action", false)
	}
}

func (m *CallManager) sendJoinLocked(room *ActiveRoomState, now time.Time) {
	room.lastJoin = now
	m.sendJoinToLocked(room, room.Coordinator)
}

// sendJoinToLocked asks the coordinator (or the leader of an election) to admit us. Every attempt
// carries a new salt: a coordinator that took us in once refuses the same pair as a replay.
func (m *CallManager) sendJoinToLocked(room *ActiveRoomState, to types.PeerID) {
	if m.doorHoldsJoinLocked(room) {
		return // a call with a door takes no join before the opener's ticket
	}
	m.rotateJoinSaltLocked(room)
	m.sendLocked(room, to, signaling.ActionJoin, m.joinPayloadLocked(room))
}

// rotateJoinSaltLocked gives the join about to be sent a fresh 16-byte salt. A rejoin in the same
// room must not reuse the salt the coordinator's guard has already admitted: the guard would take
// it for a replay and hold the member out until the pair expires (two windows, ~120 s), exactly
// what a member whose answer was lost cannot afford. A heartbeat after admission keeps the salt.
func (m *CallManager) rotateJoinSaltLocked(room *ActiveRoomState) {
	salt := make([]byte, media.JoinSalt3Len)
	if _, err := rand.Read(salt); err != nil {
		// The room keeps the salt it had: a join without one is refused, an old one is only a
		// replay risk the next attempt covers.
		m.warnOnce("joinsalt", "Could not make a join salt, reusing the previous one", "err", err)
		return
	}
	room.JoinSalt = salt
}

func (m *CallManager) joinPayloadLocked(room *ActiveRoomState) signaling.JoinPayload {
	return signaling.JoinPayload{Profile: room.MyProfile, Proof: signaling.JoinProof(room.RoomKey, room.CallID, m.selfID),
		KX: m.kxPublicLocked(room), SK: m.signPublicLocked(room), JoinSalt: append([]byte(nil), room.JoinSalt...),
		DoorV: m.doorVersionLocked(room), Ticket: m.doorTicketLocked(room)}
}

// heartbeatPayloadLocked is what a member repeats after admission. It carries the salt the
// coordinator admitted, not the latest one sent: a JOIN lost on the way rotates the salt but is
// never admitted, and a heartbeat with it is dropped by the call/2 bridge until the tree times the
// member out. The coordinator echoes the admitted salt in the voice manifest.
func (m *CallManager) heartbeatPayloadLocked(room *ActiveRoomState) signaling.JoinPayload {
	p := m.joinPayloadLocked(room)
	if len(room.AdmittedSalt) == media.JoinSalt3Len {
		p.JoinSalt = append([]byte(nil), room.AdmittedSalt...)
	}
	return p
}

// toCoordinatorLocked routes a request to the coordinator, or handles it in place if we are it.
func (m *CallManager) toCoordinatorLocked(room *ActiveRoomState, action signaling.SignalAction, data any) {
	if !room.IsCoordinator {
		m.sendLocked(room, room.Coordinator, action, data)
		return
	}
	switch action {
	case signaling.ActionStreamRegister:
		m.registerStreamLocked(room, data.(signaling.StreamAnnouncePayload))
	case signaling.ActionStreamUnregister:
		m.unregisterStreamLocked(room, data.(string), m.selfID)
	case signaling.ActionStreamSubscribe:
		m.subscribeLocked(room, data.(signaling.StreamSubscribePayload))
	case signaling.ActionStreamUnsub:
		m.unsubscribeLocked(room, data.(string), m.selfID)
	case signaling.ActionStreamReparent:
		m.reparentLocked(room, m.selfID, data.(signaling.ReparentPayload), m.now())
	case signaling.ActionReport:
		m.reportLocked(room, m.selfID, data.(signaling.ReportPayload), m.now())
	case signaling.ActionStreamWeak:
		m.weakLocked(room, m.selfID, data.(signaling.StreamWeakPayload))
	}
}

// ---------------------------------------------------------------------------------------------
// Plumbing

func (m *CallManager) encodeLocked(room *ActiveRoomState, action signaling.SignalAction, data any) ([]byte, error) {
	return signaling.EncodeSignedSignal(m.signer, action, room.CallID, m.selfID, room.Epoch, data)
}

func (m *CallManager) sendLocked(room *ActiveRoomState, to types.PeerID, action signaling.SignalAction, data any) {
	if to == m.selfID || to == (types.PeerID{}) {
		return
	}
	b, err := m.encodeLocked(room, action, data)
	if err != nil {
		m.warnOnce("encode:"+string(action), "Failed to encode call signal", "action", action, "err", err)
		return
	}
	m.sendRawLocked(room, to, action, b)
}

func (m *CallManager) floodLocked(room *ActiveRoomState, action signaling.SignalAction, data any) {
	b, err := m.encodeLocked(room, action, data)
	if err != nil {
		m.warnOnce("encode:"+string(action), "Failed to encode call signal", "action", action, "err", err)
		return
	}
	for _, n := range room.Dispatcher.VoiceNeighbors() {
		m.sendRawLocked(room, n, action, b)
	}
}

// byDatagramToo reports whether a signal goes by datagram as well as by stream: the ones that say
// their sender is alive, and the media key. A mobile link's stream can stall for many seconds
// behind a burst of loss while datagrams still pass (the sound kept flowing): a member that heard
// no heartbeat for two seconds took the call over from a coordinator that was alive, splitting the
// call in two, and a new media key stuck behind the stall silenced whoever waited for it. All of
// them are small, and taking one twice changes nothing.
func byDatagramToo(a signaling.SignalAction) bool {
	switch a {
	case signaling.ActionCoordinatorHeartbeat, signaling.ActionMemberHeartbeat, signaling.ActionPing, signaling.ActionPong,
		signaling.ActionMediaKey:
		return true
	}
	return false
}

// sendRawLocked sends an encoded signal to a peer: sealed if it can be, by datagram too if
// byDatagramToo says so. The receiver takes the first copy (flooded signals by MsgID; the rest are
// idempotent).
func (m *CallManager) sendRawLocked(room *ActiveRoomState, to types.PeerID, action signaling.SignalAction, b []byte) {
	b = m.sealSignalLocked(room, to, b)
	ob := room.Dispatcher.Outbox()
	if byDatagramToo(action) {
		ob.Send(to, media.ClassAudio, transport.SignalLossy, b)
	}
	ob.Send(to, media.ClassControl, transport.Signal, b) // the outbox logs drops
}

func (m *CallManager) notifyAnnounceLocked(a signaling.StreamAnnouncePayload) {
	onAnn, onInfo := m.OnStreamAnnounced, m.OnStreamInfo
	if onAnn == nil && onInfo == nil {
		return
	}
	m.later(func() {
		if onAnn != nil {
			onAnn(a.StreamID, a.Broadcaster, a.MediaType, a.BitrateKbps)
		}
		if onInfo != nil {
			onInfo(a)
		}
	})
}
