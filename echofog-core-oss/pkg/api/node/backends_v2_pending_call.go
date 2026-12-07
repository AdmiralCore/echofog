package node

import (
	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/pkg/dto"
)

// v2PendingCall answers ErrV2NotBuilt for the call domain until its protocol 2 backend is attached. One stub type
// per backend interface, so that a backend embeds the stubs of its own domain only (E19-2b).
type v2PendingCall struct{}

func (v2PendingCall) ActiveGroupCall(groupID string) (GroupCall, bool) {
	return GroupCall{}, false
}

func (v2PendingCall) CallCatchUpView(slot string) bool { return false }

func (v2PendingCall) CallStreamStats(streamID string) (StreamStatsDTO, error) {
	return StreamStatsDTO{}, ErrV2NotBuilt
}

func (v2PendingCall) CaptureRTPBudget(streamID string) int {
	return 0
}

func (v2PendingCall) EndGroupCall(groupID, callID string) error {
	return ErrV2NotBuilt
}

func (v2PendingCall) EndRoomCall(groupID, room, callID string) error {
	return ErrV2NotBuilt
}

func (v2PendingCall) GetCallManager() *call.CallManager {
	return nil
}

func (v2PendingCall) GetCallPath() CallPath {
	return CallPath{}
}

func (v2PendingCall) GetCallRelays() []CallRelay {
	return nil
}

func (v2PendingCall) GetCallRoster() dto.CallRosterDTO {
	return dto.CallRosterDTO{}
}

func (v2PendingCall) GetCallSlots() []dto.CallMediaSlotDTO {
	return nil
}

func (v2PendingCall) InviteToCall(pubKeyHex string) (CallInvite, error) {
	return CallInvite{}, ErrV2NotBuilt
}

func (v2PendingCall) JoinCall(callID string, coordPeerID string) (string, error) {
	return "", ErrV2NotBuilt
}

func (v2PendingCall) KeepGroupCallAlive(groupID, callID, coordinator string) error {
	return ErrV2NotBuilt
}

func (v2PendingCall) KeepRoomCallAlive(groupID, room, callID, coordinator string) error {
	return ErrV2NotBuilt
}

func (v2PendingCall) DeclineCall(string) error { return nil }

func (v2PendingCall) LeaveCall() error {
	return ErrV2NotBuilt
}

func (v2PendingCall) LeaveRoomCall(groupID, room, callID string) error {
	return ErrV2NotBuilt
}

func (v2PendingCall) ListStreamQualities() []dto.StreamQualityDTO {
	return nil
}

func (v2PendingCall) PublishCaptureRTP(role string, packet []byte) {
}

func (v2PendingCall) ReportCallMember(peerHex, reason string) error {
	return ErrV2NotBuilt
}

func (v2PendingCall) RequestRelayChange(streamID string) error {
	return ErrV2NotBuilt
}

func (v2PendingCall) SetCallBackdrop(name string) error {
	return ErrV2NotBuilt
}

func (v2PendingCall) SetCaptureEncoder(role string, enc CaptureEncoder) error {
	return ErrV2NotBuilt
}

func (v2PendingCall) SetDisplayRate(hz int) {
}

func (v2PendingCall) SetUploadCapacity(kbps int) error {
	return ErrV2NotBuilt
}

func (v2PendingCall) SetMicMuted(muted bool) {}

func (v2PendingCall) SetVADState(speaking bool, audioDb float64) {
}

func (v2PendingCall) SetupCallCallbacks(
	onActiveSpeaker func(speaker string, speaking bool, db float32),
	onStreamAnnounced func(streamID string, broadcaster string, mediaType string, bitrate int),
	onStreamClosed func(streamID string),
	onTopologyUpdated func(epoch uint64, coordinator string),
) {
}

func (v2PendingCall) SetupCallMediaCallbacks(onSlot func(dto.CallMediaSlotDTO), onKicked func(reason string)) {
}

func (v2PendingCall) SetupStreamInfoCallback(fn func(info dto.StreamInfoDTO)) {
}

func (v2PendingCall) StartGroupCall(groupID string) (GroupCall, error) {
	return GroupCall{}, ErrV2NotBuilt
}

func (v2PendingCall) StartRoomCall(groupID, room string) (GroupCall, error) {
	return GroupCall{}, ErrV2NotBuilt
}

func (v2PendingCall) StartScreenShare(streamID string, bitrate int) error {
	return ErrV2NotBuilt
}

func (v2PendingCall) StartStream(streamID, mediaType, qualityID string) error {
	return ErrV2NotBuilt
}

func (v2PendingCall) StopScreenShare(streamID string) error {
	return ErrV2NotBuilt
}

func (v2PendingCall) SubmitCallAnswer(sdpAnswer string) error {
	return ErrV2NotBuilt
}

func (v2PendingCall) SwitchCallRelay(via string) error {
	return ErrV2NotBuilt
}

func (v2PendingCall) UnwatchStream(streamID string) error {
	return ErrV2NotBuilt
}

func (v2PendingCall) UpdateStreamQuality(streamID, qualityID string) error {
	return ErrV2NotBuilt
}

func (v2PendingCall) WatchStream(streamID string) error {
	return ErrV2NotBuilt
}

func (v2PendingCall) RestartCallBridge() (string, error) { return "", ErrV2NotBuilt }

func (v2PendingCall) RebuildCallBridge() (string, error) { return "", ErrV2NotBuilt }

func (v2PendingCall) RequestCallKeyframe(string) bool { return false }

func (v2PendingCall) SetupCallLinkCallback(func(up bool)) {}
