package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/services/call/door"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/internal/v2/call/callnet"
	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/relay"
	"github.com/echofog/echofog-core/pkg/api/types"
)

var (
	// ErrCallConfig reports a CallsConfig without a host, a transport or a signer.
	ErrCallConfig = errors.New("app: call layer needs a host with a transport, and a signer")
	// ErrNoCall reports a call operation outside a call.
	ErrNoCall = errors.New("app: not in a call")
)

// defaultRelayCapacity is how many members a node of unknown reachability feeds in a call tree.
const defaultRelayCapacity = 2

// admitTTL bounds how stale the room roster is when media is admitted: a new member's media is
// dropped for at most this long, and one who left is dropped within it. It also bounds the roster
// reads to a few per second, however many datagrams arrive.
const admitTTL = 100 * time.Millisecond

// CallHost is the part of *node.Runtime the call layer of the app uses.
type CallHost interface {
	CallTransport() *callnet.Transport
	SetCallAdmit(f func(device [32]byte) bool)
	Session(ctx context.Context, peer node.DeviceID, opt node.DialOpt) (node.Peer, *mux.Session, error)
}

// CallsConfig builds a Calls.
type CallsConfig struct {
	Host   CallHost
	Signer signaling.Signer
	Self   types.PeerID
	// RelayCapacity is how many members this node can feed in a call tree (0: a leaf); nil means 2.
	RelayCapacity func() int
	// RelayOnly marks a node reachable only through relays.
	RelayOnly func() bool
	// Meet, when set, gives the meeting secret and the anchors of the account of a device, as its
	// introduction named them; nil results for a device they are not known of.
	Meet func(peer node.DeviceID) ([]byte, []objects.Anchor)
	Now  func() time.Time
}

// Calls owns the call manager of a v2 node (T9.4): the v1 call layer (trees, layers, bridge to the
// webview) over the call transport of the v2 sessions. Media is admitted only from the members of
// the room this node is in.
type Calls struct {
	cfg  CallsConfig
	host CallHost
	cm   *call.CallManager
	now  func() time.Time

	mu sync.Mutex  // serialises Join and Leave
	wh *WhisperCtl // whisper of a voice room, nil when the host cannot do it (whisper.go)
}

// NewCalls builds the call manager over the host's call transport. The manager sends its signals
// plain: the session already seals them (call/2 carries them, T9.3b).
func NewCalls(cfg CallsConfig) (*Calls, error) {
	if cfg.Host == nil || cfg.Signer == nil || cfg.Host.CallTransport() == nil {
		return nil, ErrCallConfig
	}
	c := &Calls{cfg: cfg, host: cfg.Host, now: cfg.Now}
	if c.now == nil {
		c.now = time.Now
	}
	c.cm = call.NewCallManager(cfg.Host.CallTransport(), cfg.Signer, cfg.Self)
	c.cm.SetPlainSignals(true)
	c.cm.SetPeerConnector(c.connect)
	return c, nil
}

// Whisper is the whisper of a voice room, nil when this node cannot do it (EnableWhisper).
func (c *Calls) Whisper() *WhisperCtl { return c.wh }

// Manager is the v1 call manager running over the v2 sessions.
func (c *Calls) Manager() *call.CallManager { return c.cm }

// SetLifecycle gives the call manager the node's lifecycle: a room lives no longer than the node it
// was joined on, so stopping the node ends it (CALLS-STOP-1).
func (c *Calls) SetLifecycle(ctx context.Context) { _ = c.cm.Start(ctx) }

// Stop leaves the call when the runtime stops: the room, its streams and its media admit end with
// the node, and the members are told while the transport still carries it.
func (c *Calls) Stop() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.wh != nil {
		c.wh.leave()
	}
	err := c.cm.Stop()
	c.host.SetCallAdmit(nil)
	return err
}

// SetDoorEnv gives the call layer the app's view of the calls that have a door (MSG-KNOCK-1b).
func (c *Calls) SetDoorEnv(env call.DoorEnv) { c.cm.SetDoorEnv(env) }

// DoorAsk asks the coordinator candidates for a challenge for the active call with a door.
func (c *Calls) DoorAsk(callID string, to []types.PeerID) error { return c.cm.DoorAsk(callID, to) }

// SetDoorTicket hands the opener's ticket to the active call and sends the join.
func (c *Calls) SetDoorTicket(callID string, ticket []byte) error {
	return c.cm.SetDoorTicket(callID, ticket)
}

// DoorSeatNodes lists the accounts that hold a seat in the active call with a door.
func (c *Calls) DoorSeatNodes(callID string) [][32]byte { return c.cm.DoorSeatNodes(callID) }

// DoorCoordinator is the coordinator of the active call with this id as the call layer knows it.
func (c *Calls) DoorCoordinator(callID string) (types.PeerID, bool) {
	s, ok := c.cm.Snapshot()
	if !ok || s.CallID != callID || s.Coordinator == (types.PeerID{}) {
		return types.PeerID{}, false
	}
	return s.Coordinator, true
}

// SetMemberGate and EvictOutsiders keep the members of a group's call in step with the group.
func (c *Calls) SetMemberGate(gate, gone func(roomID string, peer types.PeerID) bool) {
	c.cm.SetMemberGate(gate, gone)
}

// EvictOutsiders takes out of the call of roomID those the gate does not allow now.
func (c *Calls) EvictOutsiders(roomID string) { c.cm.EvictOutsiders(roomID) }

// DoorNodeLeftGroup takes the seats of an account that left the group out of the call.
func (c *Calls) DoorNodeLeftGroup(callID string, node [32]byte) { c.cm.DoorNodeLeftGroup(callID, node) }

// DatagramFloor is the datagram payload the call's paths carry now (callnet.Transport.DatagramFloor):
// what a capture sizes its packets to so that a unit travels as one datagram.
func (c *Calls) DatagramFloor() int {
	if c.cfg.Host != nil {
		if tr := c.cfg.Host.CallTransport(); tr != nil {
			return tr.DatagramFloor()
		}
	}
	return callnet.MaxDatagram
}

// Self is this node's ID in calls.
func (c *Calls) Self() types.PeerID { return c.cfg.Self }

// connect opens (or reuses) the session with a tree neighbour the call layer wants to reach. The
// dial is explicit: a person was named for this call, so the country policy leaves it alone (the
// same as an invitation; V2-FIELD-1).
func (c *Calls) connect(ctx context.Context, id types.PeerID) error {
	opt := node.DialOpt{Explicit: true}
	if c.cfg.Meet != nil {
		// the way through the anchor of the peer, when what finds it there is known
		opt.MeetSecret, opt.Anchors = c.cfg.Meet(node.DeviceID(id))
	}
	_, _, err := c.host.Session(ctx, node.DeviceID(id), opt)
	// a call is a reason for a direct path, however the session was opened (services.md §6.4 step 1)
	if a, ok := c.host.(interface{ AskDirect(node.DeviceID) }); ok && err == nil {
		a.AskDirect(node.DeviceID(id))
	}
	return err
}

// ErrCallForm reports a call ID or a coordinator that is not in the form of the protocol.
var ErrCallForm = errors.New("app: not a call")

// checkCall holds what names a call to the bounds of CallSignal (services.md 4.3): the ID of 1..128
// ASCII letters, digits, ".", "-" and "_"; the coordinator a device ID in hex, or none for a call
// this node coordinates.
func checkCall(callID, coordinator string) error {
	if len(callID) < 1 || len(callID) > chatpb.MaxCallID {
		return ErrCallForm
	}
	for _, b := range []byte(callID) {
		if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '.' || b == '-' || b == '_') {
			return ErrCallForm
		}
	}
	if coordinator != "" {
		if b, err := hex.DecodeString(coordinator); err != nil || len(b) != len(types.PeerID{}) {
			return ErrCallForm
		}
	}
	return nil
}

// Join enters the room of an invite and returns the SDP offer of the local WebRTC bridge. The
// invite is the room secret; only its hash goes on the wire. An empty coordinator means this node
// coordinates, as in v1.
func (c *Calls) Join(callID, coordinator string, uploadKbps int, backdrop string) (string, error) {
	if err := checkCall(callID, coordinator); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, in := c.cm.Snapshot(); in {
		return "", errors.New("app: already in a call")
	}
	var coord types.PeerID
	if b, err := hex.DecodeString(coordinator); err == nil && len(b) == len(coord) {
		copy(coord[:], b)
	}
	if coord == (types.PeerID{}) {
		coord = c.cfg.Self
	}
	roomID, roomKey, err := roomOf(callID)
	if err != nil {
		return "", err
	}
	profile := tree.PeerNodeProfile{
		PeerID:           c.cfg.Self,
		UploadKbps:       uploadKbps,
		MaxRelayChildren: c.relayCapacity(),
		RelayOnly:        c.cfg.RelayOnly != nil && c.cfg.RelayOnly(),
		Backdrop:         backdrop,
		RTT:              10 * time.Millisecond,
		LastHeartbeat:    c.now(),
	}
	cache := newMemberCache(c.roster, c.now, admitTTL)
	c.host.SetCallAdmit(cache.allow)
	if err := c.cm.JoinRoom(roomID, coord, roomKey, profile); err != nil {
		chat.Journal(nil, "call not joined", "call", dlCallID(callID), "reason", chat.ErrorClass(err))
		c.host.SetCallAdmit(nil)
		return "", err
	}
	offer, err := c.cm.GetBridgeOffer()
	if err != nil {
		_ = c.cm.LeaveRoom()
		c.host.SetCallAdmit(nil)
		return "", err
	}
	if c.wh != nil {
		c.wh.enter(callID)
	}
	chat.Journal(nil, "call joined", "call", dlCallID(callID))
	return offer, nil
}

func (c *Calls) relayCapacity() int {
	if c.cfg.RelayCapacity != nil {
		return c.cfg.RelayCapacity()
	}
	return defaultRelayCapacity
}

func (c *Calls) roster() []types.PeerID {
	s, ok := c.cm.Snapshot()
	if !ok {
		return nil
	}
	return s.Members
}

// Leave exits the room and stops admitting media.
func (c *Calls) Leave() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.wh != nil {
		c.wh.leave()
	}
	err := c.cm.LeaveRoom()
	c.host.SetCallAdmit(nil)
	chat.Journal(nil, "call left", "result", chat.ErrorClass(err))
	return err
}

// CallPathMember is one other member of the call and the kind of path this node has with it.
type CallPathMember struct {
	Peer types.PeerID
	Link string // "direct", "relay" or "none"
	// DirectTried says a direct path to the member is something this node attempts. False: a relayed
	// link is not a failed direct one, nobody tried.
	DirectTried bool
}

// CallPath is how a v2 call reaches its members and the route in effect, for the path badge and
// panel. Proxy says calls are on a relay because a proxy is on, not by the user's route setting.
type CallPath struct {
	InCall     bool
	Route      string // "auto", "direct" or "relay"
	Proxy      bool
	Members    []CallPathMember
	SendKbps   int
	PresetKbps int
}

// CallRelay is a live session a call can be relayed through.
type CallRelay struct {
	Peer      types.PeerID
	Connected bool
}

// Path reports the call's route and the link of every member. The link is read from the live
// session: a direct path where the route allows one, a relay path otherwise, and none when the
// route allows no path at all. Route and the proxy come from the runtime when it reports them.
func (c *Calls) Path() CallPath {
	p := CallPath{Route: "auto", Members: []CallPathMember{}}
	s, ok := c.cm.Snapshot()
	if !ok {
		return p
	}
	p.InCall = true
	p.SendKbps, p.PresetKbps = c.cm.SendRate()
	if cr, ok := c.host.(interface{ CallRoute() route.Route }); ok {
		p.Route = cr.CallRoute().String()
	}
	if er, ok := c.host.(interface{ EgressStatus() node.EgressStatus }); ok {
		p.Proxy = er.EgressStatus().Active
	}
	tr := c.host.CallTransport()
	members := append([]types.PeerID(nil), s.Members...)
	sort.Slice(members, func(i, j int) bool { return members[i].String() < members[j].String() })
	for _, id := range members {
		if id == c.cfg.Self {
			continue
		}
		link := "none"
		if tr != nil {
			// Relayed first: under call_route=relay DirectLink counts a relay path too, and a
			// direct path is not allowed to carry media at all.
			switch {
			case tr.Relayed(id):
				link = "relay"
			case p.Route == "relay":
				link = "none"
			case tr.DirectLink(id):
				link = "direct"
			}
		}
		m := CallPathMember{Peer: id, Link: link}
		if dr, ok := c.host.(interface{ DirectTried(node.DeviceID) bool }); ok {
			m.DirectTried = dr.DirectTried(node.DeviceID(id))
		}
		p.Members = append(p.Members, m)
	}
	return p
}

// Relays lists the connected relay-flagged sessions a call can be relayed through. A node that is
// not a relay, or has no live session, is not a relay this call can use.
func (c *Calls) Relays() []CallRelay {
	out := []CallRelay{}
	rc, ok := c.host.(interface{ RelayCandidates() []relay.Candidate })
	if !ok {
		return out
	}
	for _, cand := range rc.RelayCandidates() {
		if cand.Flags&objects.FlagRelay == 0 || !cand.Connected {
			continue
		}
		out = append(out, CallRelay{Peer: types.PeerID(cand.Device), Connected: true})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Peer.String() < out[j].Peer.String() })
	return out
}

// NetDrops are the media datagrams the transport dropped sending and receiving.
func (c *Calls) NetDrops() (out, in uint64) {
	s := c.host.CallTransport().Stats()
	return s.SendNoPath, s.DroppedRate
}

// memberCache answers "is this device in the room" from the room roster, read at most once per
// TTL: media arrives at thousands of datagrams a second and the roster is a copy under a lock.
type memberCache struct {
	src func() []types.PeerID
	now func() time.Time
	ttl time.Duration

	mu  sync.Mutex
	at  time.Time
	set map[[32]byte]struct{}
}

func newMemberCache(src func() []types.PeerID, now func() time.Time, ttl time.Duration) *memberCache {
	return &memberCache{src: src, now: now, ttl: ttl}
}

func (m *memberCache) allow(device [32]byte) bool {
	if m.src == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.now(); m.set == nil || t.Sub(m.at) >= m.ttl {
		next := make(map[[32]byte]struct{})
		for _, p := range m.src() {
			next[p] = struct{}{}
		}
		m.set, m.at = next, t
	}
	_, ok := m.set[device]
	return ok
}

// roomOf is the call layer's id and epoch-0 key of a call: derived from the invite for an ordinary call. A call
// with a door has the bound id as its id and **a random key**: nothing in a link or an announcement derives it
// (services.md 9.3 exception, 9.4.9); a knocker gets the current key from the coordinator when it is seated.
// managerRoomID is the id the call layer knows a call by: the room derived from the call's secret (or the door's own id). The app and the
// screen name a call by its secret, the call layer by this.
func managerRoomID(callID string) string {
	if door.ValidID(callID) {
		return callID
	}
	id, _ := call.DeriveRoom(callID)
	return id
}

func roomOf(callID string) (string, []byte, error) {
	if !door.ValidID(callID) {
		id, key := call.DeriveRoom(callID)
		return id, key, nil
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return "", nil, err
	}
	return callID, key, nil
}
