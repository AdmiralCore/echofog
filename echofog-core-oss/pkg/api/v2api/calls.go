package v2api

import (
	"context"
	"errors"
	"sort"
	"sync"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/services/call/bridge"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/dto"
)

// The calls backend the desktop facade and the phone share (E19-CALL-CORE-1): the invitation, the room, the
// loopback bridge to the page and who is where. Streams of the screen, the calls of groups and the path of a call
// stay with the facade, which embeds this.

// Calls is the part of *app.Calls a call needs.
type Calls interface {
	Manager() *call.CallManager
	Self() types.PeerID
	Join(callID, coordinator string, uploadKbps int, backdrop string) (string, error)
	Leave() error
}

var _ Calls = (*app.Calls)(nil)

// CallSender sends the invitation to a call: a message of the chat with the person.
type CallSender interface {
	ChatSend(ctx context.Context, ref app.ChatRef, req app.SendReq) (convlog.Message, error)
}

// DeviceSigner signs call signals with the device key.
func DeviceSigner(dev *identity.Device) signaling.Signer { return deviceSigner{dev} }

type deviceSigner struct{ dev *identity.Device }

func (s deviceSigner) CreateSignature(data []byte) ([]byte, error) { return s.dev.Sign(data) }

func (s deviceSigner) GetMyPubKey() types.PeerPublicKey {
	var k types.PeerPublicKey
	copy(k[:], s.dev.Public()[1:])
	return k
}

// ErrCallLayerOff: the layer a call needs is not there.
var ErrCallLayerOff = errors.New("the call layer is not attached")

// DefaultUploadKbps is the upstream bandwidth a call assumes until it is declared.
const DefaultUploadKbps = 10000

// CallInvite is a sent invitation: what both sides need to join the room, and the chat message that carries it,
// with its state, so the caller can tell whether the other side has been reached at all.
type CallInvite struct {
	CallID      string `json:"callId"`
	Coordinator string `json:"coordinator"`
	MessageID   string `json:"messageId"`
	State       string `json:"state"`
}

// CallBackend is the calls of protocol 2.
type CallBackend struct {
	calls Calls

	// AfterJoin and OnCoordinator are what a facade adds (the knock at a door, telling a group who coordinates);
	// both are set before the backend is used.
	AfterJoin     func(callID, coordinator string)
	OnCoordinator func(coordinator types.PeerID)

	mu       sync.Mutex
	sender   CallSender
	upload   int    // declared upstream bandwidth used to size call streams
	backdrop string // the animated background the others see on our call tile
	// node names the account of a call member (SetMemberNodes); nil: the roster carries none
	node func(types.PeerID) (string, bool)
}

// SetMemberNodes tells the backend whose account a call member (a device) is. The call keeps naming its
// members by device; the roster carries the account beside each.
func (b *CallBackend) SetMemberNodes(node func(types.PeerID) (string, bool)) {
	b.mu.Lock()
	b.node = node
	b.mu.Unlock()
}

// NewCallBackend builds the backend over the call layer.
func NewCallBackend(c Calls) *CallBackend { return &CallBackend{calls: c} }

// SetSender gives the backend the chats the invitations travel in.
func (b *CallBackend) SetSender(s CallSender) {
	b.mu.Lock()
	b.sender = s
	b.mu.Unlock()
}

func (b *CallBackend) cm() *call.CallManager { return b.calls.Manager() }

// UploadKbps is the declared upstream bandwidth, or the default.
func (b *CallBackend) UploadKbps() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.upload > 0 {
		return b.upload
	}
	return DefaultUploadKbps
}

// InviteToCall invites a contact to a call: a message of the chat that carries the secret of the call and who
// coordinates it, the invitation of v1 (the chat shows it as a call, convlog.CallInvitePrefix).
func (b *CallBackend) InviteToCall(pubKeyHex string) (CallInvite, error) {
	b.mu.Lock()
	g := b.sender
	b.mu.Unlock()
	if g == nil {
		return CallInvite{}, ErrCallLayerOff
	}
	ctx, cancel := Ctx()
	defer cancel()
	id := call.NewInviteSecret()
	coord := b.calls.Self().String()
	text := convlog.CallInvitePrefix + id + "/" + coord
	var m convlog.Message
	err := AsContact(pubKeyHex, func(node string) (err error) {
		m, err = g.ChatSend(ctx, app.ChatRef{Kind: app.KindDM, ID: node}, app.SendReq{Text: text})
		return err
	})
	if err != nil && m.ID == "" {
		return CallInvite{}, Err(err)
	}
	return CallInvite{CallID: id, Coordinator: coord, MessageID: m.ID, State: m.State}, Err(err)
}

func (b *CallBackend) GetCallManager() *call.CallManager { return b.cm() }

// JoinCall enters the room of an invite and returns the SDP offer of the loopback bridge.
func (b *CallBackend) JoinCall(callID string, coordPeerID string) (string, error) {
	b.mu.Lock()
	backdrop := b.backdrop
	b.mu.Unlock()
	offer, err := b.calls.Join(callID, coordPeerID, b.UploadKbps(), backdrop)
	if err == nil && b.AfterJoin != nil {
		b.AfterJoin(callID, coordPeerID)
	}
	return offer, err
}

// SubmitCallAnswer delivers the frontend WebRTC SDP answer to the Go loopback bridge.
func (b *CallBackend) SubmitCallAnswer(sdpAnswer string) error {
	return b.cm().SubmitBridgeAnswer(sdpAnswer)
}

func (b *CallBackend) LeaveCall() error { return b.calls.Leave() }

func (b *CallBackend) SetVADState(speaking bool, audioDb float64) {
	b.cm().SetVADState(speaking, float32(audioDb))
}

func (b *CallBackend) RestartCallBridge() (string, error) { return b.cm().RestartBridgeOffer() }

func (b *CallBackend) RebuildCallBridge() (string, error) { return b.cm().RebuildBridgeOffer() }

func (b *CallBackend) RequestCallKeyframe(streamID string) bool {
	return b.cm().RequestKeyframe(streamID)
}

func (b *CallBackend) SetupCallLinkCallback(onLink func(up bool)) {
	if onLink != nil {
		b.cm().OnMediaLink = onLink
	}
}

// SlotDTO is what the page is told about one playback slot of the bridge.
func SlotDTO(ev bridge.SlotEvent) dto.CallMediaSlotDTO {
	return dto.CallMediaSlotDTO{Slot: ev.Slot, Kind: ev.Kind, Peer: ev.Peer, StreamID: ev.StreamID, Active: ev.Active}
}

func (b *CallBackend) SetupCallMediaCallbacks(onSlot func(dto.CallMediaSlotDTO), onKicked func(reason string)) {
	cm := b.cm()
	if onSlot != nil {
		cm.OnMediaSlot = func(ev bridge.SlotEvent) { onSlot(SlotDTO(ev)) }
	}
	if onKicked != nil {
		cm.OnKicked = onKicked
	}
}

// SetupTopologyCallback calls fn when the tree of the call changes or the call gets another coordinator.
func (b *CallBackend) SetupTopologyCallback(fn func(epoch uint64, coordinator string)) {
	if fn == nil {
		return
	}
	cm := b.cm()
	cm.OnTopologyUpdated = func(manifest *tree.TreeManifest) {
		if manifest != nil {
			fn(manifest.Epoch, manifest.Coordinator.String())
		}
	}
	cm.OnCoordinatorChanged = func(newCoordinator types.PeerID, epoch uint64) {
		if b.OnCoordinator != nil {
			b.OnCoordinator(newCoordinator)
		}
		fn(epoch, newCoordinator.String())
	}
}

func (b *CallBackend) GetCallSlots() []dto.CallMediaSlotDTO {
	out := []dto.CallMediaSlotDTO{}
	for _, ev := range b.cm().MediaSlots() {
		out = append(out, SlotDTO(ev))
	}
	return out
}

// GetCallRoster lists the members of the active call (empty when not in a call).
func (b *CallBackend) GetCallRoster() dto.CallRosterDTO {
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
	node := b.node
	b.mu.Unlock()
	r.People = callPeople(append([]types.PeerID{b.calls.Self(), s.Coordinator}, s.Members...), node)
	for p, bd := range s.Backdrops {
		if r.Backdrops == nil {
			r.Backdrops = make(map[string]string, len(s.Backdrops))
		}
		r.Backdrops[p.String()] = bd
	}
	return r
}

// callPeople lists whose account each of the call members is: every member ID once, those nobody
// can name left out.
func callPeople(members []types.PeerID, node func(types.PeerID) (string, bool)) []dto.CallMemberDTO {
	if node == nil {
		return nil
	}
	var out []dto.CallMemberDTO
	seen := make(map[types.PeerID]bool, len(members))
	for _, m := range members {
		if seen[m] {
			continue
		}
		seen[m] = true
		if account, ok := node(m); ok {
			out = append(out, dto.CallMemberDTO{Peer: m.String(), Node: account})
		}
	}
	return out
}

// SetCallBackdrop picks the animated background the others see on this node's call tile ("" for
// the plain one). It is kept for the calls joined later too.
func (b *CallBackend) SetCallBackdrop(name string) error {
	if tree.CleanBackdrop(name) != name {
		return errors.New("a backdrop name is lowercase letters, digits and dashes")
	}
	b.mu.Lock()
	b.backdrop = name
	b.mu.Unlock()
	b.cm().SetBackdrop(name)
	return nil
}

func (b *CallBackend) ReportCallMember(peerHex, reason string) error {
	var id types.PeerID
	if err := id.UnmarshalText([]byte(peerHex)); err != nil {
		return err
	}
	return b.cm().ReportMember(id, reason)
}

// SetUploadCapacity declares the local upstream bandwidth (kbps) used to validate stream quality.
func (b *CallBackend) SetUploadCapacity(kbps int) error {
	if kbps <= 0 {
		return errors.New("upload capacity must be positive")
	}
	b.mu.Lock()
	b.upload = kbps
	b.mu.Unlock()
	b.cm().SetUploadCapacity(kbps)
	return nil
}
