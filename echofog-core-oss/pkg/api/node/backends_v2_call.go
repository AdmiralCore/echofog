package node

import (
	"errors"
	"sync"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/call/callnet"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"github.com/echofog/echofog-core/pkg/dto"
)

var errCallLayerOff = v2api.ErrCallLayerOff

// v2Calls is the part of *app.Calls the protocol 2 calls backend uses (T9.4).
type v2Calls interface {
	v2api.Calls
	NetDrops() (out, in uint64)
	Path() app.CallPath
	Relays() []app.CallRelay
	DatagramFloor() int
}

var _ v2Calls = (*app.Calls)(nil)

// v2CallBackend is the protocol 2 calls and streams backend. A call itself (the invitation, the room, the
// bridge to the window) is the backend the phone has too (v2api.CallBackend); the screen, the calls of groups and
// the path of a call are added here. The call manager, the trees, the layers and the WebRTC bridge are the v1 ones
// (the format of the media inside the sealed sessions is v1's for 0.3.0); only the way they reach the other members
// differs, and it is the app layer's.
type v2CallBackend struct {
	v2CallRest
	*v2api.CallBackend
	calls v2Calls

	mu sync.Mutex
	gc v2GroupCalls // the calls of groups, once attached (backends_v2_groupcall.go)
	// node names the account of a call member (AttachV2CallNodes); nil: the roster carries none
	node func(types.PeerID) (string, bool)
	// names says how this device shows an account (AttachV2CallNames, v2_callnames.go)
	names func(node string) (string, []byte)
}

// v2CallRest answers what no layer of v2 answers yet; it sits one level deeper than the shared backend, whose
// methods win.
type v2CallRest struct{ v2PendingCall }

var _ callBackend = (*v2CallBackend)(nil)

func newV2CallBackend(c v2Calls) *v2CallBackend {
	b := &v2CallBackend{CallBackend: v2api.NewCallBackend(c), calls: c}
	b.AfterJoin = b.knockAfterJoin // a call with a door: the room waits for an opener's ticket
	b.OnCoordinator = b.announceDoorCoordinator
	return b
}

// AttachV2Calls gives the facade the v2 call layer: calls, streams and the capture of the screen
// answer from it from now on. At protocol 1 it does nothing.
func (n *NodeApi) AttachV2Calls(c v2Calls) {
	if c == nil || n.node == nil || n.node.Cfg == nil || !n.node.Cfg.IsV2() {
		return
	}
	n.backends.call = newV2CallBackend(c)
}

var errV2NoCall = errors.New("not in a call")

func (b *v2CallBackend) cm() *call.CallManager { return b.calls.Manager() }

func (b *v2CallBackend) StartScreenShare(streamID string, bitrate int) error {
	return b.cm().StartScreenShare(streamID, "screen", bitrate)
}

func (b *v2CallBackend) StopScreenShare(streamID string) error {
	return b.cm().StopScreenShare(streamID)
}

func (b *v2CallBackend) SetDisplayRate(hz int) { b.cm().SetDisplayRate(hz) }

func (b *v2CallBackend) WatchStream(streamID string) error { return b.cm().WatchStream(streamID) }

func (b *v2CallBackend) UnwatchStream(streamID string) error { return b.cm().UnwatchStream(streamID) }

// CallCatchUpView asks the window to catch up with the live picture on one playback slot.
func (b *v2CallBackend) CallCatchUpView(slot string) bool { return b.cm().CatchUpView(slot) }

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
	b.SetupTopologyCallback(onTopologyUpdated)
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

// GetCallRoster is the roster of the shared backend with the account of each member and how this device names it.
func (b *v2CallBackend) GetCallRoster() dto.CallRosterDTO {
	r := b.CallBackend.GetCallRoster()
	s, ok := b.cm().Snapshot()
	if !ok {
		return r
	}
	b.mu.Lock()
	node, names := b.node, b.names
	b.mu.Unlock()
	r.People = callPeople(append([]types.PeerID{b.calls.Self(), s.Coordinator}, s.Members...), node)
	if node != nil {
		v2api.NameCallPeople(&r, names)
	}
	return r
}

func (b *v2CallBackend) RequestRelayChange(streamID string) error {
	return b.cm().RequestRelayChange(streamID)
}

// ListStreamQualities returns every broadcast preset and whether the current upload capacity sustains it.
func (b *v2CallBackend) ListStreamQualities() []dto.StreamQualityDTO {
	upload := b.UploadKbps()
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
	if !q.FitsUpload(b.UploadKbps()) {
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
