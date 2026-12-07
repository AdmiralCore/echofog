package call

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/bridge"
	"github.com/echofog/echofog-core/internal/services/call/internal/calllog"
	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// JoinRoom enters a group call with a specified coordinator and room E2EE key.
func (m *CallManager) JoinRoom(callID string, coordinator types.PeerID, roomKey []byte, profile tree.PeerNodeProfile) error {
	if len(roomKey) != 32 {
		m.logger.Warn("Call join refused: bad room key", "call_id", calllog.Call(callID), "key_len", len(roomKey))
		return ErrInvalidRoomKey
	}

	m.mu.Lock()
	if m.activeRoom != nil {
		active := m.activeRoom.CallID
		m.mu.Unlock()
		m.logger.Warn("Call join refused: already in a call", "call_id", calllog.Call(callID), "active_call", calllog.Call(active))
		return ErrCallAlreadyActive
	}

	ctx, cancel := context.WithCancel(m.lifeCtx)
	engine := tree.NewStreamTreeEngine()
	profile.PeerID = m.selfID
	profile.Backdrop = tree.CleanBackdrop(profile.Backdrop)
	now := m.now()

	room := &ActiveRoomState{
		CallID:         callID,
		Coordinator:    coordinator,
		IsCoordinator:  coordinator == m.selfID,
		RoomKey:        append([]byte(nil), roomKey...),
		StreamEngine:   engine,
		LastCoordPulse: now,
		LastTreePulse:  now,
		ConnectedPeers: make(map[types.PeerID]tree.PeerNodeProfile),
		MyProfile:      profile,
		Cancel:         cancel,
		memberSeen:     make(map[types.PeerID]time.Time),
		reportedLost:   make(map[types.PeerID]time.Time),
		reports:        make(map[types.PeerID]map[types.PeerID]time.Time),
		banned:         make(map[types.PeerID]bool),
		reparentAsked:  make(map[string]time.Time),
		suspects:       make(map[types.PeerID]bool),
		localStreams:   make(map[string]signaling.StreamAnnouncePayload),
		localByRole:    make(map[string]string),
		watching:       make(map[string]bool),
		announces:      make(map[string]signaling.StreamAnnouncePayload),
		rewind:         newRewindHub(func() time.Time { return m.now() }, m.rewindCfg),
		seen:           make(map[floodKey]time.Time),
		keyframeSent:   make(map[string]time.Time),
		keyframeServed: make(map[string]time.Time),
		keyframeOwed:   make(map[string]keyframeAsk),
		keyframeLog:    make(map[string][]time.Time),
		keyframeUpOwed: make(map[string]struct{}),
		feedback:       make(map[string]map[types.PeerID]viewerReport),
		paths:          make(map[string]map[types.PeerID]*viewerPath),
		weakKeyframe:   make(map[string]time.Time),
		layers:         make(map[string]map[types.PeerID]*childLayers),
		ownLevel:       make(map[string]media.Congestion),
		sentFeedback:   make(map[string]media.Feedback),
		seenPaths:      make(map[types.PeerID]seenPath),
		mediaPaths:     make(map[types.PeerID]seenPath),
		keyframesAsked: make(map[string]uint64),
		startedAt:      now,
		waitingSince:   now,
		lastStatsLog:   now,
		memberKX:       make(map[types.PeerID][]byte),
		memberSK:       make(map[types.PeerID][]byte),
	}
	if coordinator == m.selfID {
		room.coordSince = now
	}
	if c, ok := m.sender.(transport.DropCounter); ok {
		room.lastDrops = c.LinkDrops() // the media lines count from the call's start
		room.overflowDrops = room.lastDrops
	}
	if kx, err := ecdh.X25519().GenerateKey(rand.Reader); err == nil {
		room.kxPriv = kx // without one this node keeps the room key, as an older one does
	}
	room.MyProfile.SignalKX = m.signalKXLocked(room)
	if _, sk, err := ed25519.GenerateKey(rand.Reader); err == nil && !m.olderNode {
		room.signPriv = sk // without one the call's units go unsigned, as with an older node
	}

	room.Dispatcher = media.NewMediaDispatcher(m.selfID, m.sender, m, engine)
	room.Dispatcher.SetSigningKey(room.signPriv)
	if err := room.Dispatcher.SetRoomKey(roomKey); err != nil {
		cancel()
		room.Dispatcher.Close()
		m.mu.Unlock()
		m.logger.Warn("Call join failed: room key rejected", "call_id", calllog.Call(callID), "err", err)
		return err
	}
	if m.signDir != nil || m.signedOnly {
		m.applySignCheckLocked(room)
	}
	room.Dispatcher.OnVideoNack = m.sendNack
	m.setupOutboxLocked(room)
	room.Dispatcher.OnVideoLoss = func(streamID string, _ types.PeerID) { m.requestKeyframe(streamID) }
	room.Dispatcher.OnRefInvalidate = m.sendRefInvalidate

	if b, err := bridge.NewLocalMediaBridge(bridge.Options{
		OnLocalRTP:       m.onWebviewRTP,
		OnSlot:           m.onBridgeSlot,
		OnState:          m.onBridgeLink,
		OnKeyframeNeeded: m.requestKeyframe,
		// our own preview's decoder: served like a viewer's request, by our encoder
		OnPreviewKeyframeNeeded: m.previewKeyframe,
	}); err == nil {
		room.Bridge = b
	} else {
		// the call still runs (and relays) without it, but the UI gets no audio or video
		m.logger.Warn("Media bridge could not be created, the call has no local audio or video", "call_id", calllog.Call(callID), "err", err)
	}

	room.rewind.askKeyframe = m.requestKeyframe
	if room.Bridge != nil {
		room.rewind.sink = room.Bridge
	}

	m.activeRoom = room
	if room.IsCoordinator {
		room.ConnectedPeers[m.selfID] = room.MyProfile
		room.memberSeen[m.selfID] = now
		room.joined, room.everJoined = true, true
		m.rebuildVoiceLocked(room, true)
	} else {
		m.ensureConnectedLocked(coordinator)
		m.sendJoinLocked(room, now)
	}

	m.logger.Info("Joined call room", "call_id", calllog.Call(callID), "coordinator", calllog.Peer(coordinator), "is_coord", room.IsCoordinator)
	m.emit("call:session_started", map[string]any{"call_id": callID, "coordinator": coordinator.String(), "is_coordinator": room.IsCoordinator})
	m.unlockAndFlush()

	m.roomLoops.Add(1)
	go m.runLoop(ctx, room)
	return nil
}

// LeaveRoom exits the current call and cleans up resources.
func (m *CallManager) LeaveRoom() error {
	m.mu.Lock()
	room := m.activeRoom
	if room == nil {
		m.mu.Unlock()
		return nil
	}
	m.leaveRoomLocked(room, true)
	m.mu.Unlock()
	return nil
}

// leaveRoomLocked releases a room: it tells the members when notify is set, stops the room's loop,
// forgets the streams it kept, closes the media and drops the room. Call with m.mu held.
func (m *CallManager) leaveRoomLocked(room *ActiveRoomState, notify bool) {
	// Tell the room directly; the outbox dies with the room, so bypass it.
	if notify && m.sender != nil {
		var targets []types.PeerID
		if room.IsCoordinator {
			for p := range room.ConnectedPeers {
				if p != m.selfID {
					targets = append(targets, p)
				}
			}
		} else {
			targets = []types.PeerID{room.Coordinator}
		}
		if leave, err := m.encodeLocked(room, signaling.ActionLeave, nil); err == nil {
			sender, log := m.sender, m.logger
			for _, t := range targets {
				b := m.sealSignalLocked(room, t, leave)
				go func(t types.PeerID) {
					if err := sender.SendRawFrame(t, transport.Signal, b); err != nil {
						// the peer finds out from the missing heartbeats, only later
						log.Debug("Could not tell a call peer that we left", "peer", calllog.Peer(t), "err", err)
					}
				}(t)
			}
		} else {
			m.logger.Warn("Failed to encode call leave signal", "err", err)
		}
	}

	m.logSummaryLocked(room)
	// The streams of the room end with it: their books go before the media dispatcher closes.
	for id := range room.localStreams {
		room.Dispatcher.ForgetStream(id)
	}
	for id := range room.watching {
		room.Dispatcher.ForgetStream(id)
	}
	room.rewind.close()
	room.Cancel()
	room.Dispatcher.Close()
	if room.Bridge != nil {
		_ = room.Bridge.Close() // the bridge logs its own close failure
	}
	m.activeRoom = nil
	// the stage is the call's: its rule, its judge and its gate go with it (stage.md §6.3, M6)
	m.signedOnly, m.stageJudge = false, nil
	m.stageMuted.Store(false)
	m.voiceConstant.Store(false) // the next call's answer says it anew
	m.micMuted.Store(false)

	m.logger.Info("Left call room", "call_id", calllog.Call(room.CallID), "was_coord", room.IsCoordinator,
		"duration", time.Since(room.startedAt).Round(time.Second).String())
	m.emit("call:session_ended", map[string]any{"call_id": room.CallID})
}

// roomLifeEnded tears a room down when its lifecycle ended under it (the node is going): the
// members are told and the media released here, as LeaveRoom would, because nobody else will.
func (m *CallManager) roomLifeEnded(room *ActiveRoomState) {
	m.mu.Lock()
	if m.activeRoom == room {
		m.leaveRoomLocked(room, true)
	}
	m.mu.Unlock()
}

// ---------------------------------------------------------------------------------------------
// Coordinator role

func (m *CallManager) admitLocked(room *ActiveRoomState, peer types.PeerID, profile tree.PeerNodeProfile, joinSalt []byte, now time.Time) {
	profile.PeerID = peer
	profile.Backdrop = tree.CleanBackdrop(profile.Backdrop)
	// The manifest echoes the salt of the admitted join, so the member's heartbeats carry a salt
	// the call/2 bridge knows (a lost JOIN rotates the salt without admitting it).
	if len(joinSalt) == media.JoinSalt3Len {
		profile.JoinSalt = append([]byte(nil), joinSalt...)
	} else {
		profile.JoinSalt = nil
	}
	prev, known := room.ConnectedPeers[peer]
	if known && prev.Backdrop != profile.Backdrop {
		room.backdropsChanged = true
	}
	if len(profile.SignalKX) != 32 {
		profile.SignalKX = nil
	}
	newKX := known && string(prev.SignalKX) != string(profile.SignalKX)
	room.ConnectedPeers[peer] = profile
	room.memberSeen[peer] = now
	delete(room.suspects, peer)
	room.StreamEngine.UpdatePeerProfile(profile)
	m.ensureConnectedLocked(peer)
	// A member taken back in after a timeout that outlived no key change still has the key the
	// room speaks: it was out of the tree, not away, and a rotation would only leave it unable to
	// open what reaches it now. Any other (re)join brings a key the member did not have.
	keyAtTimeout, wasTimedOut := room.timedOut[peer]
	delete(room.timedOut, peer)
	rekey := newKX || (!known && !(wasTimedOut && keyAtTimeout == room.keyEpoch))
	if !known {
		m.logger.Info("Call member joined", "call_id", calllog.Call(room.CallID), "peer", calllog.Peer(peer),
			"members", len(room.ConnectedPeers), "upload_kbps", profile.UploadKbps, "relay_children", profile.MaxRelayChildren)
		m.sendRoomKeysLocked(room, peer, now) // before its tree place: it can open what reaches it at once
		m.rebuildVoiceLocked(room, rekey)
	} else if newKX {
		m.rebuildVoiceLocked(room, true) // it restarted: the others must seal its signals to the new key
	}
	m.sendRoomSyncLocked(room, peer)
}

func (m *CallManager) sendRoomSyncLocked(room *ActiveRoomState, peer types.PeerID) {
	rs := signaling.RoomSyncPayload{Voice: room.VoiceManifest, Streams: room.StreamEngine.Snapshot()}
	for _, ann := range room.announces {
		rs.Announces = append(rs.Announces, ann)
	}
	m.sendLocked(room, peer, signaling.ActionRoomSync, rs)
}

// removeMemberLocked drops a member; reason says why ("left", "timeout", "parent lost", "kicked").
func (m *CallManager) removeMemberLocked(room *ActiveRoomState, peer types.PeerID, reason string) {
	m.doorRemovedLocked(room, peer, reason)
	delete(room.ConnectedPeers, peer)
	delete(room.memberSeen, peer)
	if reason == "left" {
		m.logger.Info("Call member left", "call_id", calllog.Call(room.CallID), "peer", calllog.Peer(peer), "members", len(room.ConnectedPeers))
	} else {
		m.logger.Warn("Removing call member", "call_id", calllog.Call(room.CallID), "peer", calllog.Peer(peer), "reason", reason, "members", len(room.ConnectedPeers))
	}
	m.emit("call:member_removed", map[string]any{"call_id": room.CallID, "peer": peer.String()})

	// A member that left or was kicked goes without the key the others go on with, and without its
	// keys here. One lost to a timeout or a silent parent has not left: it is out of the voice tree,
	// so no media reaches it meanwhile, and when its line comes back it is that member again. Keep
	// its key exchange keys: otherwise its own join looks like a restart and rotates the key it
	// still has, which is exactly what leaves it unable to open what reaches it on return.
	networkReason := reason == "timeout" || reason == "reported silent by a child"
	if networkReason {
		if room.timedOut == nil {
			room.timedOut = make(map[types.PeerID]uint64)
		}
		room.timedOut[peer] = room.keyEpoch // the key it goes on holding
	} else {
		delete(room.memberKX, peer)
		delete(room.memberSK, peer)
		delete(room.timedOut, peer)
		delete(room.takenOver, peer)
		delete(room.pendingKeys, peer)
	}
	m.rebuildVoiceLocked(room, reason == "left" || reason == "kicked")
	changed, closed := room.StreamEngine.RemovePeer(peer)
	for _, sm := range changed {
		m.floodLocked(room, signaling.ActionStreamTreeUpdate, sm)
	}
	for _, id := range closed {
		m.logger.Info("Closing stream of a member that is gone", "stream", id, "broadcaster", calllog.Peer(peer))
		m.floodLocked(room, signaling.ActionStreamClose, id)
		m.closeStreamLocalLocked(room, id)
	}
	if ob := room.Dispatcher.Outbox(); ob != nil {
		ob.Forget(peer)
	}
	if len(room.keyWait) > 0 {
		// it is not here to confirm any more; the others' confirmations still decide the switch
		delete(room.keyWait, peer)
		if len(room.keyWait) == 0 {
			m.releaseKeySwitchLocked(room, m.now())
		}
	}
}

// ensureConnectedLocked dials a tree neighbour in the background if we have no link to it.
func (m *CallManager) ensureConnectedLocked(peer types.PeerID) {
	if m.connector == nil || peer == m.selfID || peer == (types.PeerID{}) {
		return
	}
	if l, ok := m.sender.(transport.DirectLink); ok && l.DirectLink(peer) {
		return
	}
	now := m.now()
	if now.Sub(m.connecting[peer]) < connectRetryInterval {
		return
	}
	m.connecting[peer] = now
	connect := m.connector
	// m.lifeCtx is read under m.mu, held here: the dial must not outlive the node either.
	life := m.lifeCtx
	go func() {
		ctx, cancel := context.WithTimeout(life, 5*time.Second)
		defer cancel()
		if err := connect(ctx, peer); err != nil {
			// a tree neighbour we cannot reach gets no media from us and sends us none
			m.warnOnce("connect:"+peer.String(), "Could not reach call peer", "peer", calllog.Peer(peer), "err", err)
			return
		}
		m.logger.Debug("Connected to call peer", "peer", calllog.Peer(peer))
	}()
}
