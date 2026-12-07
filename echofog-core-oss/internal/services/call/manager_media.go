package call

import (
	"errors"
	"github.com/pion/rtp"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/bridge"
	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/videolayer"
)

// activeBridge returns the media bridge of the current room. The bridge locks itself, and an
// offer can wait seconds for ICE gathering, so callers use it after m.mu is released: holding
// even the read lock that long would stall the room tick and signaling behind a pending writer.
func (m *CallManager) activeBridge() (*bridge.LocalMediaBridge, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	inCall := m.activeRoom != nil
	if !inCall || m.activeRoom.Bridge == nil {
		return nil, inCall
	}
	return m.activeRoom.Bridge, true
}

// GetBridgeOffer retrieves the WebRTC SDP Offer from the local media loopback bridge.
func (m *CallManager) GetBridgeOffer() (string, error) {
	br, inCall := m.activeBridge()
	if br == nil {
		err := errors.New("call room or media bridge not initialized")
		m.logger.Warn("UI asked for a media bridge offer without a bridge", "in_call", inCall, "err", err)
		return "", err
	}
	return br.CreateOffer() // the bridge logs its own failures
}

// SubmitBridgeAnswer sets the WebRTC SDP Answer from the Wails frontend to complete the loopback handshake.
func (m *CallManager) SubmitBridgeAnswer(sdpAnswer string) error {
	br, inCall := m.activeBridge()
	if br == nil {
		err := errors.New("call room or media bridge not initialized")
		m.logger.Warn("UI sent a media bridge answer without a bridge", "in_call", inCall, "err", err)
		return err
	}
	m.voiceConstant.Store(voiceConstantIn(sdpAnswer))
	return br.SetRemoteAnswer(sdpAnswer)
}

// RestartBridgeOffer makes the offer that restarts a broken link to the UI's media, without leaving
// the call; the UI answers it with SubmitBridgeAnswer.
func (m *CallManager) RestartBridgeOffer() (string, error) {
	br, _ := m.activeBridge()
	if br == nil {
		return "", errors.New("call room or media bridge not initialized")
	}
	return br.RestartOffer()
}

// SetVADState notifies peers whether the local microphone is active: at once, or with a constant voice at the next
// time of the indicator (vadTickLocked).
func (m *CallManager) SetVADState(speaking bool, audioDb float32) {
	if m.whispering.Load() || m.stageMuted.Load() {
		// the room must not learn that a whisperer, or a listener in a stage, talks: not to the room, not to its own screen
		speaking, audioDb = false, 0
	}
	m.mu.Lock()
	room := m.activeRoom
	if room == nil {
		m.mu.Unlock()
		return
	}
	room.vadSpeaking = speaking
	if !m.voiceConstant.Load() {
		m.floodLocked(room, signaling.ActionVADState, signaling.VADPayload{Speaker: m.selfID, Speaking: speaking, AudioDb: audioDb})
	}
	if cb := m.OnActiveSpeaker; cb != nil {
		self := m.selfID
		m.later(func() { cb(self, speaking, audioDb) })
	}
	m.unlockAndFlush()
}

// SetMicMuted says whether the window closed its microphone.
func (m *CallManager) SetMicMuted(muted bool) { m.micMuted.Store(muted) }

// bigRoom is the size above which a closed microphone sends no voice at all. Whoever watches the link learns that it
// is closed, not when its owner speaks; in a smaller call the stream goes on.
const bigRoom = 8

func (m *CallManager) closedInABigRoom() bool {
	if !m.micMuted.Load() {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.activeRoom != nil && len(m.activeRoom.ConnectedPeers) > bigRoom
}

// PublishAudio sends one encoded audio unit (an RTP packet from the UI) to the room.
func (m *CallManager) PublishAudio(payload []byte) error {
	if m.stageMuted.Load() {
		return nil // a listener in a stage: the core sends nothing, not even silence (stage.md §6.1)
	}
	if m.closedInABigRoom() {
		return nil
	}
	if m.whispering.Load() {
		// the one road of the microphone into the room: no speech leaves while a whisper goes on
		if payload = whisperSilence(payload, m.voiceConstant.Load()); payload == nil {
			return nil
		}
	}
	d := m.dispatcher()
	if d == nil {
		return ErrNotInCall
	}
	return d.BroadcastLocalAudio(payload)
}

// PublishVideo sends one encoded video unit of a local stream down its distribution tree.
func (m *CallManager) PublishVideo(streamID string, payload []byte) error {
	m.mu.RLock()
	room := m.activeRoom
	var local bool
	if room != nil {
		_, local = room.localStreams[streamID]
	}
	m.mu.RUnlock()
	if room == nil {
		return ErrNotInCall
	}
	if !local {
		return ErrNoLocalStream
	}
	return room.Dispatcher.BroadcastLocalVideo(streamID, payload)
}

// LocalEncoder is a capture the app encodes itself instead of the webview (the desktop's own
// screen capture): the rate control and the keyframe requests of its role go to it.
type LocalEncoder interface {
	SetBitrate(bps uint64)
	RequestKeyframe()
}

// ViewerScreens is a LocalEncoder that picks its frame rate for its viewers' screens: with every
// bitrate it is given their refresh rates (0: not known).
type ViewerScreens interface {
	SetViewerRates(hz []int)
}

// SetLocalEncoder hands the rate and keyframe requests of a capture role to enc; nil gives them
// back to the webview's encoder.
func (m *CallManager) SetLocalEncoder(role string, enc LocalEncoder) {
	m.mu.Lock()
	if enc == nil {
		delete(m.encoders, role)
	} else {
		m.encoders[role] = enc
	}
	if room := m.activeRoom; room != nil {
		m.reannounceRecoveryLocked(room, role)
	}
	m.unlockAndFlush()
}

// PublishLocalRTP sends one RTP packet of a capture encoded outside the webview, the way the
// bridge sends the webview's. A screen also plays on the preview track: the webview has no capture
// of its own to show the broadcaster then. The preview takes only the base layer at PreviewMaxFPS
// (preview_gate.go); the viewers get the packet as before, before the preview's decision is made.
func (m *CallManager) PublishLocalRTP(role string, packet []byte) {
	if role == bridge.RoleScreen || role == bridge.RoleCamera {
		m.noteSentRTP(role, packet)
	}
	m.onBridgeRTP(role, packet)
	if role != bridge.RoleScreen {
		return
	}
	m.mu.RLock()
	var br *bridge.LocalMediaBridge
	var streamID string
	if room := m.activeRoom; room != nil {
		br, streamID = room.Bridge, room.localByRole[role]
	}
	m.mu.RUnlock()
	if br == nil || streamID == "" {
		return
	}
	// the preview's own copy, renumbered in a row (FREEZE-3c G1): the viewers got the original above
	if out, ok := m.preview.forward(packet, m.now()); ok {
		_ = br.PushLocalPreview(streamID, out) // the bridge logs failures, rate limited
	}
}

// previewKeyframe serves the preview's decoder, which asks for a keyframe when it starts.
func (m *CallManager) previewKeyframe(streamID string) {
	m.mu.Lock()
	if room := m.activeRoom; room != nil {
		if _, local := room.localStreams[streamID]; local {
			m.handleKeyframeRequestLocked(room, m.selfID, streamID, m.now())
		}
	}
	m.unlockAndFlush()
}

// captureRole maps a stream media type onto the bridge transceiver that captures it.
func captureRole(mediaType string) string {
	if mediaType == "camera" {
		return bridge.RoleCamera
	}
	return bridge.RoleScreen
}

// onWebviewRTP takes an RTP packet of the webview's capture. Its header extensions are the
// browser's: an element that looks like our layer mark is not one (nothing marks the webview's
// capture), and is blanked before the packet goes out, so neither this node nor any relay or
// viewer takes it for layers. Only the app's own capture (PublishLocalRTP) marks its packets.
func (m *CallManager) onWebviewRTP(role string, payload []byte) {
	if role != bridge.RoleMic && role != bridge.RoleScreenAudio {
		payload = videolayer.Strip(payload)
	}
	m.onBridgeRTP(role, payload)
}

func (m *CallManager) onBridgeRTP(role string, payload []byte) {
	if role == bridge.RoleWhisper {
		// the whisper branch never reaches the room: it goes to the whisper service only
		if cb := m.OnWhisperRTP; cb != nil {
			var p rtp.Packet
			if p.Unmarshal(payload) == nil && len(p.Payload) <= 120 {
				cb(p.Payload)
			}
		}
		return
	}
	if role == bridge.RoleMic {
		if err := m.PublishAudio(payload); err != nil {
			m.publishFailed(role, "", err)
		}
		return
	}
	video := role
	if role == bridge.RoleScreenAudio {
		video = bridge.RoleScreen // the sound belongs to the screen stream
	}
	m.mu.RLock()
	streamID := ""
	if m.activeRoom != nil {
		streamID = m.activeRoom.localByRole[video]
	}
	m.mu.RUnlock()
	if streamID == "" {
		// the UI sends a capture the room was never told about (StartStream missing or failed)
		m.debugOnce("nostream:"+role, "Dropped UI capture with no stream started for it", "role", role)
		return
	}
	var err error
	if role == bridge.RoleScreenAudio {
		err = m.PublishStreamAudio(streamID, payload)
	} else {
		err = m.PublishVideo(streamID, payload)
	}
	if err != nil {
		m.publishFailed(role, streamID, err)
	}
}

// publishFailed logs a local unit that could not be sent, e.g. a video frame too large to seal.
func (m *CallManager) publishFailed(role, streamID string, err error) {
	if errors.Is(err, ErrNotInCall) {
		return // the capture outlives the call by a few packets
	}
	if errors.Is(err, ErrNoLocalStream) {
		// same after a stop; only worth a look if it goes on
		m.debugOnce("publish:"+role+":stopped", "Dropped local media of a stopped stream", "role", role, "stream", streamID)
		return
	}
	m.warnOnce("publish:"+role+":"+err.Error(), "Failed to send local media", "role", role, "stream", streamID, "err", err)
}

// PublishStreamAudio sends one encoded audio unit of a local stream (a screen's sound) down the
// stream's tree, to its viewers only.
func (m *CallManager) PublishStreamAudio(streamID string, payload []byte) error {
	m.mu.RLock()
	room := m.activeRoom
	var local bool
	if room != nil {
		_, local = room.localStreams[streamID]
	}
	m.mu.RUnlock()
	if room == nil {
		return ErrNotInCall
	}
	if !local {
		return ErrNoLocalStream
	}
	return room.Dispatcher.BroadcastLocalStreamAudio(streamID, payload)
}

func (m *CallManager) onBridgeLink(up bool) {
	m.mu.RLock()
	cb := m.OnMediaLink
	m.mu.RUnlock()
	if cb != nil {
		cb(up)
	}
}

func (m *CallManager) onBridgeSlot(ev bridge.SlotEvent) {
	m.mu.RLock()
	cb := m.OnMediaSlot
	m.mu.RUnlock()
	if cb != nil {
		cb(ev)
	}
}

// MediaSlots lists which remote source plays on each UI track (for a reloaded UI).
func (m *CallManager) MediaSlots() []bridge.SlotEvent {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.activeRoom == nil || m.activeRoom.Bridge == nil {
		return nil
	}
	return m.activeRoom.Bridge.Slots()
}

// CatchUpView asks the window to catch up with the live picture on one playback slot (bridge.CatchUp).
func (m *CallManager) CatchUpView(slot string) bool {
	br, _ := m.activeBridge()
	return br != nil && br.CatchUp(slot)
}

// MediaStats returns media counters of the active room.
func (m *CallManager) MediaStats() media.DispatcherStats {
	if d := m.dispatcher(); d != nil {
		return d.Stats()
	}
	return media.DispatcherStats{}
}

// StreamDiag is what one stream does on this node now, for the stats a viewer or a broadcaster
// opens on its tile. Counters are totals; the app turns them into rates.
type StreamDiag struct {
	media.StreamCounters
	Own             bool   // this node broadcasts it
	SendKbps        int    // own stream: the cap the rate control gives the encoder now
	VideoSent       uint64 // video fragments the outbox sent, all streams together
	VideoDropped    uint64 // ... it dropped because a peer's queue was full
	VideoFailed     uint64 // ... whose send failed
	KeyframesServed uint64 // keyframe requests served as a broadcaster
	KeyAsks         KeyframeAsks
	// Regulator is the rate control of an own stream (nil: not the node's own).
	Regulator *RegulatorDiag
	// Link is the way the stream takes; SentFeedback what the node last reported on a stream it
	// watches (nil: nothing).
	Link         *LinkDiag
	SentFeedback *media.Feedback
	// Rx is what came in of a watched stream (nil: an own one); KeyframesAsked the key pictures
	// this node asked for on it.
	Rx             *media.StreamRx
	KeyframesAsked uint64
	// the sound of the call, all of it: units sent, played here and dropped by a full queue
	AudioSent, AudioDelivered, AudioDropped uint64
	Incomplete                              uint64           // units that never had all their fragments
	Bridge                                  *bridge.Counters // the link to the window (nil: none)
	Usage                                   Usage
}

// StreamDiag returns the counters of a stream in the active call (false: no call).
func (m *CallManager) StreamDiag(streamID string) (StreamDiag, bool) {
	m.mu.Lock() // reading takes the reason of the cuts since the last read
	room := m.activeRoom
	if room == nil || room.Dispatcher == nil {
		m.mu.Unlock()
		return StreamDiag{}, false
	}
	d := room.Dispatcher
	_, own := room.localStreams[streamID]
	kbps, _ := m.sendRateLocked(room)
	var reg *RegulatorDiag
	if own {
		reg = m.regulatorDiagLocked(room)
	}
	link, sent := m.linkDiagLocked(room, streamID), m.sentFeedbackLocked(room, streamID)
	asked, br := room.keyframesAsked[streamID], room.Bridge
	m.mu.Unlock()
	st := d.Stats()
	out := StreamDiag{StreamCounters: d.StreamStats()[streamID], Own: own,
		VideoSent: st.Outbox.Sent[media.ClassVideo], VideoDropped: st.Outbox.Dropped[media.ClassVideo],
		VideoFailed: st.Outbox.Failed[media.ClassVideo], KeyframesServed: m.keyframesServed.Load(), KeyAsks: m.KeyframeAsks()}
	if own {
		out.SendKbps, out.Regulator = kbps, reg
	}
	out.Link, out.SentFeedback = link, sent
	if !own {
		rx := d.StreamRx(streamID)
		out.Rx = &rx
	}
	out.KeyframesAsked = asked
	out.AudioSent, out.AudioDropped = st.Outbox.Sent[media.ClassAudio], st.Outbox.Dropped[media.ClassAudio]
	out.AudioDelivered, out.Incomplete = st.AudioDelivered, st.IncompleteUnits
	if br != nil {
		c := br.Counters()
		out.Bridge = &c
	}
	out.Usage = m.usage.sample(time.Now())
	return out, true
}

// SendRate is the bitrate the rate control gives this node's streams now, against the bitrate
// their presets ask for; both 0 when it broadcasts nothing.
func (m *CallManager) SendRate() (kbps, presetKbps int) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.sendRateLocked(m.activeRoom)
}

// sendRateLocked is the rate control's rate for the node's streams now, and what their presets ask
// for. The control only takes a step once per its window, and its first step is the preset; until
// then the encoder sends at the preset it started with, so that, not a zero it never had, is the
// rate to report. m.mu must be held.
func (m *CallManager) sendRateLocked(room *ActiveRoomState) (kbps, presetKbps int) {
	if room == nil || len(room.localStreams) == 0 {
		return 0, 0
	}
	for _, ann := range room.localStreams {
		presetKbps += ann.BitrateKbps
	}
	kbps = int(room.sendRate.kbps)
	if kbps == 0 {
		kbps = presetKbps
	}
	return kbps, presetKbps
}

// KeyframeAsks counts the key pictures this node asked of its own encoder, by reason (PIC-KF-0).
type KeyframeAsks struct{ Viewer, Rewind, User uint64 }

// KeyframeAsks is what the node asked of its own encoder so far.
func (m *CallManager) KeyframeAsks() KeyframeAsks {
	return KeyframeAsks{Viewer: m.keyAskViewer.Load(), Rewind: m.keyAskRewind.Load(), User: m.keyAskUser.Load()}
}

// countKeyAsk counts one key picture asked of the own encoder, by its reason.
func (m *CallManager) countKeyAsk(reason string) {
	switch reason {
	case keyframeForViewer:
		m.keyAskViewer.Add(1)
	case keyframeForRewind:
		m.keyAskRewind.Add(1)
	case keyframeForUser:
		m.keyAskUser.Add(1)
	}
}

// KeyframesServed counts keyframe requests that reached this node as a broadcaster.
func (m *CallManager) KeyframesServed() uint64 { return m.keyframesServed.Load() }

func (m *CallManager) handleIncomingAudio(payload []byte, from types.PeerID) error {
	d := m.dispatcher()
	if d == nil {
		return nil
	}
	return d.ProcessIncomingAudio(payload, from)
}

func (m *CallManager) handleIncomingVideo(payload []byte, from types.PeerID) error {
	d := m.dispatcher()
	if d == nil {
		return nil
	}
	return d.ProcessIncomingVideo(payload, from)
}

// OnLocalAudio implements media.LocalMediaConsumer.
func (m *CallManager) OnLocalAudio(packet *media.MediaPacket) {
	m.mu.RLock()
	room, tap := m.activeRoom, m.OnMedia
	m.mu.RUnlock()
	if tap != nil {
		tap(packet)
	}
	if room == nil {
		return
	}
	m.mu.RLock()
	br := room.Bridge // a rebuild replaces it in the running call
	m.mu.RUnlock()
	if br != nil {
		_ = br.PushRemoteAudio(packet) // the bridge logs failures, rate limited
	}
}

// OnLocalVideo implements media.LocalMediaConsumer: a stream's video, or its sound.
func (m *CallManager) OnLocalVideo(packet *media.MediaPacket) {
	m.mu.RLock()
	room, tap := m.activeRoom, m.OnMedia
	m.mu.RUnlock()
	if tap != nil {
		tap(packet)
	}
	if room == nil {
		return
	}
	// The unit goes into the buffer of its stream (when clips are allowed); while the viewer is
	// looking at the replay, the live feed does not reach the tracks.
	live, sink := room.rewind.packet(packet.Kind == media.FrameStreamAudio, packet)
	if !live || sink == nil {
		return
	}
	// the bridge logs push failures, rate limited
	if packet.Kind == media.FrameStreamAudio {
		_ = sink.PushRemoteStreamAudio(packet)
		return
	}
	_ = sink.PushRemoteVideo(packet)
}

// opusSilence is the Opus frame (a silent 20 ms CELT frame) the core sends in place of speech while a
// whisper is going on (vwhisper.md §7.1 item 3).
var opusSilence = []byte{0xF8, 0xFF, 0xFE}

// SetWhispering turns the whisper gate on or off. While it is on, the core itself keeps every road of
// the microphone into the room silent: PublishAudio sends Opus silence in place of speech and the
// speaking indicator says "not speaking", whatever the UI does (vwhisper.md §7.1). The caller sets it
// before a press returns and clears it only after the end marker went out.
func (m *CallManager) SetWhispering(active bool) { m.whispering.Store(active) }

// Whispering tells whether the whisper gate is on.
func (m *CallManager) Whispering() bool { return m.whispering.Load() }

// whisperSilence rewrites an RTP packet of the microphone so that it carries Opus silence, keeping the
// header, the sequence and the timestamp; with a constant voice the silence is as long as what it replaces. A packet that is not RTP is dropped (nil): it cannot be made
// into silence, and it must not be forwarded.
func whisperSilence(raw []byte, constant bool) []byte {
	var p rtp.Packet
	if p.Unmarshal(raw) != nil {
		return nil
	}
	if constant {
		p.Payload = silenceOfLength(len(p.Payload))
	} else {
		p.Payload = opusSilence
	}
	p.Padding, p.PaddingSize = false, 0
	out, err := p.Marshal()
	if err != nil {
		return nil
	}
	return out
}

// WhisperSupported tells whether this build has the whisper line of the media bridge (desktop).
func (m *CallManager) WhisperSupported() bool { return bridge.WhisperSupported }

// PlayWhisper plays one Opus frame of an incoming whisper on the whisper track of the bridge. seq is the
// frame's number in its whisper.
func (m *CallManager) PlayWhisper(opus []byte, seq uint32) error {
	br, _ := m.activeBridge()
	if br == nil {
		return ErrNotInCall
	}
	return br.WriteWhisper(opus, seq)
}

// ErrStageListener reports a road the local node may not use because it is a listener in a stage (stage.md §6.1).
var ErrStageListener = errors.New("call: this node is a listener in a stage")

// SetStageMuted closes every road of the local node into the room while it is a listener in a stage: the microphone, the speaking
// indicator, the start of a stream. It is a state of the call manager that a page cannot reopen; the receivers are the judge.
func (m *CallManager) SetStageMuted(muted bool) { m.stageMuted.Store(muted) }

// StageMuted tells whether the stage gate of the local node is closed.
func (m *CallManager) StageMuted() bool { return m.stageMuted.Load() }

// SetStageJudge sets who may speak in this node's call: the dispatcher drops the units of the others before reassembly, and the
// call layer drops the stream announcements of the others (nil: everybody). The call layer forgets it when the node leaves the call.
func (m *CallManager) SetStageJudge(j media.StageJudge) {
	m.mu.Lock()
	m.stageJudge = j
	var d *media.MediaDispatcher
	if m.activeRoom != nil {
		d = m.activeRoom.Dispatcher
	}
	m.mu.Unlock()
	if d != nil {
		d.SetStageJudge(j)
	}
}

// stageDeniesLocked says whether the stage judge does not let a peer speak (stage.md §6.2 item 1). Call with m.mu held.
func (m *CallManager) stageDeniesLocked(p types.PeerID) bool {
	return m.stageJudge != nil && !m.stageJudge(p)
}

// StageUnsigned tells whether this node is in a stage whose current media key carries no signers (a coordinator that cannot sign):
// the stage is mute and the host's screen must say why (stage.md §6.3, U3a).
func (m *CallManager) StageUnsigned() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	room := m.activeRoom
	if !m.signedOnly || room == nil {
		return false
	}
	if room.IsCoordinator {
		return m.signPublicLocked(room) == nil
	}
	if room.keyEpoch == 0 {
		return false // no key yet: nothing to say
	}
	_, signs := room.keySigners[room.Coordinator]
	return !signs
}

// StageAllows asks the stage judge of this node's call whether the unit of a peer may be played (true when there is none).
func (m *CallManager) StageAllows(p types.PeerID) bool {
	m.mu.RLock()
	j := m.stageJudge
	m.mu.RUnlock()
	return j == nil || j(p)
}

// InCall tells whether this node is in the call with this id.
func (m *CallManager) InCall(callID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.activeRoom != nil && m.activeRoom.CallID == callID
}

// Busy reports whether this node is in a call.
func (m *CallManager) Busy() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.activeRoom != nil
}
