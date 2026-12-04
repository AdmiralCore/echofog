package node

import (
	"encoding/hex"
	"errors"
	"sort"
	"sync"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/services/call/bridge"
	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/call/callnet"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"github.com/echofog/echofog-core/pkg/dto"
)

var errCallLayerOff = errors.New("the call layer is not attached")

// v2Calls is the part of *app.Calls the protocol 2 calls backend uses (T9.4).
type v2Calls interface {
	Manager() *call.CallManager
	Self() types.PeerID
	Join(callID, coordinator string, uploadKbps int, backdrop string) (string, error)
	Leave() error
	NetDrops() (out, in uint64)
	Path() app.CallPath
	Relays() []app.CallRelay
	DatagramFloor() int
}

var _ v2Calls = (*app.Calls)(nil)

// v2CallBackend is the protocol 2 calls and streams backend. The call manager, the trees, the layers
// and the WebRTC bridge are the v1 ones (the format of the media inside the sealed sessions is
// v1's for 0.3.0); only the way they reach the other members differs, and it is the app layer's.
// Group and room calls, the call path and the relay choice stay pending: they need the v2 chat and
// relay layers.
type v2CallBackend struct {
	v2PendingCall
	calls v2Calls
	gc    v2GroupCalls // the calls of groups, once attached (backends_v2_groupcall.go)

	mu       sync.Mutex
	upload   int    // declared upstream bandwidth used to size call streams
	backdrop string // the animated background the others see on our call tile
	// node names the account of a call member (AttachV2CallNodes); nil: the roster carries none
	node func(types.PeerID) (string, bool)
	// names says how this device shows an account (AttachV2CallNames, v2_callnames.go)
	names func(node string) (string, []byte)
}

var _ callBackend = (*v2CallBackend)(nil)

// AttachV2Calls gives the facade the v2 call layer: calls, streams and the capture of the screen
// answer from it from now on. At protocol 1 it does nothing.
func (n *NodeApi) AttachV2Calls(c v2Calls) {
	if c == nil || n.node == nil || n.node.Cfg == nil || !n.node.Cfg.IsV2() {
		return
	}
	n.backends.call = &v2CallBackend{calls: c}
}

var errV2NoCall = errors.New("not in a call")

func (b *v2CallBackend) cm() *call.CallManager { return b.calls.Manager() }

func (b *v2CallBackend) uploadKbps() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.upload > 0 {
		return b.upload
	}
	return defaultUploadKbps
}

func (b *v2CallBackend) GetCallManager() *call.CallManager { return b.cm() }

// JoinCall enters the room of an invite and returns the SDP offer of the loopback bridge.
func (b *v2CallBackend) JoinCall(callID string, coordPeerID string) (string, error) {
	b.mu.Lock()
	backdrop := b.backdrop
	b.mu.Unlock()
	offer, err := b.calls.Join(callID, coordPeerID, b.uploadKbps(), backdrop)
	if err == nil {
		if r := b.ring(); r != nil {
			_, _ = r.Accept(callID) // answers the call that rings; anything else is not one
		}
		b.knockAfterJoin(callID, coordPeerID) // a call with a door: the room waits for an opener's ticket
	}
	return offer, err
}

// SubmitCallAnswer delivers the frontend WebRTC SDP answer to the Go loopback bridge.
func (b *v2CallBackend) SubmitCallAnswer(sdpAnswer string) error {
	return b.cm().SubmitBridgeAnswer(sdpAnswer)
}

// LeaveCall leaves the call and takes back the calls of ours nobody answered.
func (b *v2CallBackend) LeaveCall() error {
	if r := b.ring(); r != nil {
		r.HangUpAll()
	}
	return b.calls.Leave()
}

func (b *v2CallBackend) StartScreenShare(streamID string, bitrate int) error {
	return b.cm().StartScreenShare(streamID, "screen", bitrate)
}

func (b *v2CallBackend) StopScreenShare(streamID string) error {
	return b.cm().StopScreenShare(streamID)
}

func (b *v2CallBackend) SetDisplayRate(hz int) { b.cm().SetDisplayRate(hz) }

func (b *v2CallBackend) WatchStream(streamID string) error { return b.cm().WatchStream(streamID) }

func (b *v2CallBackend) UnwatchStream(streamID string) error { return b.cm().UnwatchStream(streamID) }

func (b *v2CallBackend) SetVADState(speaking bool, audioDb float64) {
	b.cm().SetVADState(speaking, float32(audioDb))
}

// CallStreamStats returns the counters of one stream of the active call.
func (b *v2CallBackend) CallStreamStats(streamID string) (StreamStatsDTO, error) {
	d, ok := b.cm().StreamDiag(streamID)
	if !ok {
		return StreamStatsDTO{}, errV2NoCall
	}
	noPath, _ := b.calls.NetDrops()
	return streamStatsDTO(d, noPath), nil
}

func (b *v2CallBackend) SetupCallCallbacks(
	onActiveSpeaker func(speaker string, speaking bool, db float32),
	onStreamAnnounced func(streamID string, broadcaster string, mediaType string, bitrate int),
	onStreamClosed func(streamID string),
	onTopologyUpdated func(epoch uint64, coordinator string),
) {
	cm := b.cm()
	if onActiveSpeaker != nil {
		cm.OnActiveSpeaker = func(speaker types.PeerID, speaking bool, db float32) {
			onActiveSpeaker(speaker.String(), speaking, db)
		}
	}
	if onStreamAnnounced != nil {
		cm.OnStreamAnnounced = func(streamID string, broadcaster types.PeerID, mediaType string, bitrate int) {
			onStreamAnnounced(streamID, broadcaster.String(), mediaType, bitrate)
		}
	}
	if onStreamClosed != nil {
		cm.OnStreamClosed = func(streamID string) { onStreamClosed(streamID) }
	}
	if onTopologyUpdated != nil {
		cm.OnTopologyUpdated = func(manifest *tree.TreeManifest) {
			if manifest != nil {
				onTopologyUpdated(manifest.Epoch, manifest.Coordinator.String())
			}
		}
		cm.OnCoordinatorChanged = func(newCoordinator types.PeerID, epoch uint64) {
			b.announceDoorCoordinator(newCoordinator)
			onTopologyUpdated(epoch, newCoordinator.String())
		}
	}
}

func (b *v2CallBackend) RestartCallBridge() (string, error) { return b.cm().RestartBridgeOffer() }

func (b *v2CallBackend) RebuildCallBridge() (string, error) { return b.cm().RebuildBridgeOffer() }

func (b *v2CallBackend) RequestCallKeyframe(streamID string) bool {
	return b.cm().RequestKeyframe(streamID)
}

func (b *v2CallBackend) SetupCallLinkCallback(onLink func(up bool)) {
	if onLink != nil {
		b.cm().OnMediaLink = onLink
	}
}

func (b *v2CallBackend) SetupCallMediaCallbacks(onSlot func(dto.CallMediaSlotDTO), onKicked func(reason string)) {
	cm := b.cm()
	if onSlot != nil {
		cm.OnMediaSlot = func(ev bridge.SlotEvent) { onSlot(slotDTO(ev)) }
	}
	if onKicked != nil {
		cm.OnKicked = onKicked
	}
}

func (b *v2CallBackend) GetCallSlots() []dto.CallMediaSlotDTO {
	out := []dto.CallMediaSlotDTO{}
	for _, ev := range b.cm().MediaSlots() {
		out = append(out, slotDTO(ev))
	}
	return out
}

func (b *v2CallBackend) GetCallPath() CallPath { return v2CallPath(b.calls.Path()) }

// v2CallPath is what the window is told about the path of a protocol 2 call.
func v2CallPath(f app.CallPath) CallPath {
	p := CallPath{Members: []CallPathMember{}}
	p.InCall, p.Route, p.SendKbps, p.PresetKbps = f.InCall, f.Route, f.SendKbps, f.PresetKbps
	if !f.InCall {
		return p
	}
	reason := pathRelay
	switch {
	case f.Proxy:
		reason = pathProxy
	case f.Route == "relay":
		reason = pathSettings
	}
	var reasons []string
	for _, m := range f.Members {
		cm := CallPathMember{Peer: m.Peer.String(), Link: m.Link}
		if m.Link == "relay" {
			cm.Reason = reason
			if reason == pathRelay && !m.DirectTried {
				cm.Reason = pathNoDirect
			}
			reasons = append(reasons, cm.Reason)
			p.Relayed++
		}
		p.Members = append(p.Members, cm)
	}
	if p.Relayed > 0 {
		p.Reason = pathSummary(reasons)
		p.Hurts = pathHurts(0, p.SendKbps, p.PresetKbps)
	}
	return p
}

// GetCallRelays lists the relays a call can go through: the connected relay sessions. A v2 call is
// relayed by the sessions themselves, so these are the candidates, not a v1 relay market.
func (b *v2CallBackend) GetCallRelays() []CallRelay {
	out := []CallRelay{}
	for _, r := range b.calls.Relays() {
		out = append(out, CallRelay{PeerID: r.Peer.String(), Connected: r.Connected})
	}
	return out
}

// InviteToCall calls a contact: a call signal of its own, sent to the contact until it says it rings
// (app.Ring), no message of the chat. It is part of the one-to-one path, so it never answers the
// not-built error. The caller coordinates the call and joins it by JoinCall.
func (b *v2CallBackend) InviteToCall(pubKeyHex string) (CallInvite, error) {
	r := b.ring()
	if r == nil {
		return CallInvite{}, errCallLayerOff
	}
	var id string
	err := asContact(pubKeyHex, func(node string) error {
		to, err := hex.DecodeString(node)
		if err != nil || len(to) != 32 {
			return app.ErrCallForm
		}
		id, err = r.Start([32]byte(to))
		return err
	})
	if err != nil {
		return CallInvite{}, v2Err(err)
	}
	return CallInvite{CallID: id, Coordinator: b.calls.Self().String()}, nil
}

// ring is the keeper of the one-to-one calls, nil until the app is attached or when it has none.
func (b *v2CallBackend) ring() *app.Ring {
	g, err := b.groupCalls()
	if err != nil {
		return nil
	}
	if r, ok := g.(interface{ Ring() *app.Ring }); ok {
		return r.Ring()
	}
	return nil
}

// GetCallRoster lists the members of the active call (empty when not in a call).
func (b *v2CallBackend) GetCallRoster() dto.CallRosterDTO {
	s, ok := b.cm().Snapshot()
	if !ok {
		return dto.CallRosterDTO{}
	}
	r := dto.CallRosterDTO{CallID: s.CallID, Self: b.calls.Self().String(), Coordinator: s.Coordinator.String(), Streams: s.Streams}
	for _, m := range s.Members {
		r.Members = append(r.Members, m.String())
	}
	sort.Strings(r.Members)
	b.mu.Lock()
	node, names := b.node, b.names
	b.mu.Unlock()
	r.People = callPeople(append([]types.PeerID{b.calls.Self(), s.Coordinator}, s.Members...), node)
	if node != nil {
		v2api.NameCallPeople(&r, names)
	}
	for p, bd := range s.Backdrops {
		if r.Backdrops == nil {
			r.Backdrops = make(map[string]string, len(s.Backdrops))
		}
		r.Backdrops[p.String()] = bd
	}
	return r
}

// SetCallBackdrop picks the animated background the others see on this node's call tile ("" for
// the plain one). It is kept for the calls joined later too.
func (b *v2CallBackend) SetCallBackdrop(name string) error {
	if tree.CleanBackdrop(name) != name {
		return errors.New("a backdrop name is lowercase letters, digits and dashes")
	}
	b.mu.Lock()
	b.backdrop = name
	b.mu.Unlock()
	b.cm().SetBackdrop(name)
	return nil
}

func (b *v2CallBackend) ReportCallMember(peerHex, reason string) error {
	var id types.PeerID
	if err := id.UnmarshalText([]byte(peerHex)); err != nil {
		return err
	}
	return b.cm().ReportMember(id, reason)
}

func (b *v2CallBackend) RequestRelayChange(streamID string) error {
	return b.cm().RequestRelayChange(streamID)
}

// SetUploadCapacity declares the local upstream bandwidth (kbps) used to validate stream quality.
func (b *v2CallBackend) SetUploadCapacity(kbps int) error {
	if kbps <= 0 {
		return errors.New("upload capacity must be positive")
	}
	b.mu.Lock()
	b.upload = kbps
	b.mu.Unlock()
	b.cm().SetUploadCapacity(kbps)
	return nil
}

// ListStreamQualities returns every broadcast preset and whether the current upload capacity sustains it.
func (b *v2CallBackend) ListStreamQualities() []dto.StreamQualityDTO {
	upload := b.uploadKbps()
	out := make([]dto.StreamQualityDTO, 0, len(tree.QualityPresets))
	for _, q := range tree.QualityPresets {
		out = append(out, dto.StreamQualityDTO{
			ID: q.ID, Label: q.Label, Width: q.Width, Height: q.Height, FPS: q.FPS,
			BitrateKbps: q.BitrateKbps, Codec: q.Codec, Fits: q.FitsUpload(upload),
		})
	}
	return out
}

// allowQuality honours the user's choice of a preset above the declared upload (as v1 does): the
// declared capacity is raised to what the preset needs.
func (b *v2CallBackend) allowQuality(q tree.StreamQuality) {
	if !q.FitsUpload(b.uploadKbps()) {
		_ = b.SetUploadCapacity(q.BitrateKbps)
	}
}

// StartStream announces a broadcast at a named quality preset (e.g. "2160p60").
func (b *v2CallBackend) StartStream(streamID, mediaType, qualityID string) error {
	q, err := tree.QualityByID(qualityID)
	if err != nil {
		return err
	}
	if mediaType == "" {
		mediaType = "screen"
	}
	b.allowQuality(q)
	return b.cm().StartStream(streamID, mediaType, q)
}

func (b *v2CallBackend) UpdateStreamQuality(streamID, qualityID string) error {
	q, err := tree.QualityByID(qualityID)
	if err != nil {
		return err
	}
	b.allowQuality(q)
	return b.cm().UpdateStreamQuality(streamID, q)
}

func (b *v2CallBackend) SetupStreamInfoCallback(fn func(info dto.StreamInfoDTO)) {
	if fn == nil {
		return
	}
	b.cm().OnStreamInfo = func(a signaling.StreamAnnouncePayload) {
		fn(dto.StreamInfoDTO{
			StreamID: a.StreamID, Broadcaster: a.Broadcaster.String(), MediaType: a.MediaType,
			Bitrate: a.BitrateKbps, Width: a.Width, Height: a.Height, FPS: a.FPS, Codec: a.Codec, QualityID: a.QualityID,
		})
	}
}

// SetCaptureEncoder routes the rate and keyframe requests of a capture role ("screen") to enc;
// nil gives the role back to the webview.
func (b *v2CallBackend) SetCaptureEncoder(role string, enc CaptureEncoder) error {
	b.cm().SetLocalEncoder(role, enc)
	return nil
}

// PublishCaptureRTP sends one RTP packet of the app's own capture into the call.
func (b *v2CallBackend) PublishCaptureRTP(role string, packet []byte) {
	b.cm().PublishLocalRTP(role, packet)
}

// CaptureRTPBudget is the largest RTP packet of a stream that travels to the first relay as one
// datagram. A v2 session carries 1232 bytes at most, a noise3 path less, not the v1 QUIC budget: a
// capture that sizes its packets by the v1 figure would send every unit as two datagrams. The figure
// is the floor of the paths the call sends on now (callnet.Transport.DatagramFloor).
func (b *v2CallBackend) CaptureRTPBudget(streamID string) int {
	floor := callnet.MaxDatagram
	if b.calls != nil {
		floor = b.calls.DatagramFloor()
	}
	return media.VideoUnitBudgetFor(len(streamID), floor)
}
