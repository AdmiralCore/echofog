// Package callnet plugs the call layer (internal/services/call: trees, layers, media) into v2
// sessions (T9.3). It implements the call layer's transport port: media units are CALL_AUDIO and
// CALL_VIDEO datagrams of the session with the participant, on the path kind call_route allows
// (package route); signals go to a SignalPort.
//
// A relay between two participants carries only SEALED datagrams of their end-to-end session
// (wire.md 8.4): it cannot read, forge or reorder media, and the one nonce counter of the session
// is shared by every path, so two relay paths and a direct one never reuse a nonce.
package callnet

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// MaxDatagram is the largest media payload sent as one datagram (the 1232-byte floor of every
// path, wire.md 6.5). A larger frame is refused with transport.ErrDatagramTooLarge.
const MaxDatagram = 1232

// MinMediaDatagram is the lowest datagram floor the call layer is told. A path whose carrier takes
// less (the peer can only lower the limit) does not make this node cut every media unit into many
// small fragments: the floor stays here, and what does not fit that path is refused and counted.
const MinMediaDatagram = 600

const (
	// roomTTL is how long the room of a path counts for the floor after the last send on it.
	roomTTL = 30 * time.Second
	// maxRoomPeers bounds the peers whose room is kept.
	maxRoomPeers = 4096
)

type roomSeen struct {
	room int
	at   time.Time
}

// DatagramFloor tells the call layer what one datagram carries on this transport: the lowest room
// of the paths media was sent on lately, at most the 1232 of the specification and at least
// MinMediaDatagram. Media seals its fragments to fit it instead of losing full ones; it is read for
// every unit, so it follows the paths in use.
func (t *Transport) DatagramFloor() int {
	now := t.now()
	if c := t.floorCache.Load(); c != nil && now.Sub(c.at) < floorCacheTTL && now.Sub(c.at) >= 0 {
		return c.floor
	}
	floor := t.computeFloor(now)
	t.floorCache.Store(&floorSeen{floor: floor, at: now})
	return floor
}

// floorCacheTTL: the floor is read for every unit (thousands a second), so it is computed at most
// this often; a path that gets narrower is noticed at once by the room check of the send itself.
const floorCacheTTL = 250 * time.Millisecond

type floorSeen struct {
	floor int
	at    time.Time
}

func (t *Transport) computeFloor(now time.Time) int {
	floor := MaxDatagram
	t.roomMu.RLock()
	for _, r := range t.rooms {
		if now.Sub(r.at) <= roomTTL && r.room < floor {
			floor = r.room
		}
	}
	t.roomMu.RUnlock()
	return max(floor, MinMediaDatagram)
}

// noteRoom records the room of the path used for peer.
func (t *Transport) noteRoom(peer [32]byte, room int) {
	now := t.now()
	t.roomMu.RLock()
	r, known := t.rooms[peer]
	t.roomMu.RUnlock()
	if known && r.room == room && now.Sub(r.at) < time.Second {
		return // a send at 4000 a second need not write the map each time
	}
	t.roomMu.Lock()
	defer t.roomMu.Unlock()
	if _, known := t.rooms[peer]; !known && len(t.rooms) >= maxRoomPeers {
		for p, r := range t.rooms {
			if now.Sub(r.at) > roomTTL {
				delete(t.rooms, p)
			}
		}
		if len(t.rooms) >= maxRoomPeers {
			return
		}
	}
	t.rooms[peer] = roomSeen{room: room, at: now}
	t.floorCache.Store(nil) // a path was added or changed: the next read computes again
}

var (
	// ErrNoLink: no live session with the participant.
	ErrNoLink = errors.New("callnet: no session with the peer")
	// ErrMediaNeedsDatagram: media is never sent on a reliable stream.
	ErrMediaNeedsDatagram = errors.New("callnet: media travels only as datagrams")
)

// Links finds the live session with a participant.
type Links interface {
	Link(device [32]byte) (route.Link, bool)
}

// SignalPort carries call signals; the node implements it over call/2 (T9.1).
type SignalPort interface {
	SendSignal(to [32]byte, lossy bool, payload []byte) error
}

// Config wires a Transport.
type Config struct {
	Links   Links
	Signals SignalPort
	// Route is read on every send, so call_route can change between calls. Nil means Auto.
	Route func() route.Route
	// Admit tells whether media from a device is wanted (a member of the room being joined).
	// Media from anyone else is dropped before the call layer sees it. Nil admits everyone.
	Admit func(device [32]byte) bool
	// MaxPerSecond bounds the datagrams accepted from one device per second (a token bucket with
	// a burst of one second). Zero means DefaultMaxPerSecond. A peer cannot make this node spend
	// unbounded CPU on call frames.
	MaxPerSecond int
	// Drops tells what the node lost before and after this transport (transport.LinkDrops). Nil
	// means nothing is counted there.
	Drops func() (port, session, carrier uint64)
	// PortQueue tells how deep the node's queue of call media is (transport.PortGauge).
	PortQueue func() (now, peak int)
	// Now is the corrected clock (AD13). Nil means time.Now.
	Now func() time.Time
}

// DefaultMaxPerSecond: a 4K60 stream is about 3500 datagrams a second; the default leaves room for
// several streams relayed through this node.
const DefaultMaxPerSecond = 20000

// maxSources bounds the per-device buckets kept.
const maxSources = 1024

// Stats counts what Deliver dropped and what could not be sent.
type Stats struct {
	DroppedRoute, DroppedAdmit, DroppedUnknown, DroppedRate, SendNoPath uint64
	// SendTooLarge counts frames refused because they did not fit the path's datagram room; the
	// call layer is told with ErrDatagramTooLarge, nothing is handed to a carrier that would drop it.
	SendTooLarge uint64
	// SignalRefused counts signals the signal port refused, SignalReasons says why (a stable name
	// per reason), and LastSignalError keeps the last error text: a refused path report is not a
	// silent loss.
	SignalRefused   uint64
	SignalReasons   map[string]uint64
	LastSignalError string
}

// Transport is the call layer's transport over v2 sessions.
type Transport struct {
	cfg      Config
	mu       sync.RWMutex
	handlers map[transport.Kind]transport.Handler
	whisper  func(from [32]byte, payload []byte)
	stats    Stats
	rate     map[[32]byte]*bucket

	burst      burstMeter
	floorCache atomic.Pointer[floorSeen]
	roomMu     sync.RWMutex
	rooms      map[[32]byte]roomSeen
}

type bucket struct {
	tokens float64
	at     time.Time
}

var (
	_ transport.Transport  = (*Transport)(nil)
	_ transport.RelayAware = (*Transport)(nil)
	_ transport.DirectLink = (*Transport)(nil)
)

// New returns a transport.
func New(cfg Config) *Transport {
	return &Transport{cfg: cfg, handlers: map[transport.Kind]transport.Handler{}, rate: map[[32]byte]*bucket{},
		rooms: map[[32]byte]roomSeen{}}
}

// Inbound is one datagram received from a participant's session.
type Inbound struct {
	Device  [32]byte
	Type    uint64
	Payload []byte
	Path    mux.PathKind
}

func (t *Transport) route() route.Route {
	if t.cfg.Route == nil {
		return route.Auto
	}
	return t.cfg.Route()
}

func (t *Transport) count(f func(*Stats)) {
	t.mu.Lock()
	f(&t.stats)
	t.mu.Unlock()
}

// SendRawFrame sends a reliable frame: signals only. Media never travels reliably.
func (t *Transport) SendRawFrame(peer types.PeerID, kind transport.Kind, payload []byte) error {
	switch kind {
	case transport.Signal, transport.SignalLossy:
		return t.signal(peer, false, payload)
	}
	return ErrMediaNeedsDatagram
}

// SendUnreliableFrame sends a best-effort frame: media datagrams and lossy signals.
func (t *Transport) SendUnreliableFrame(peer types.PeerID, kind transport.Kind, payload []byte) error {
	var typ uint64
	switch kind {
	case transport.MediaAudio:
		typ = frame.DgramCallAudio
	case transport.MediaVideo:
		typ = frame.DgramCallVideo
	case transport.MediaAuth:
		typ = frame.DgramCallAuth
	case transport.SignalLossy:
		return t.signal(peer, true, payload)
	default:
		return fmt.Errorf("callnet: kind %d is not sent unreliably", kind)
	}
	if len(payload) > MaxDatagram {
		return transport.ErrDatagramTooLarge
	}
	l, ok := t.cfg.Links.Link(peer)
	if !ok {
		return ErrNoLink
	}
	if room, ok := route.Room(t.route(), l, typ); ok {
		t.noteRoom(peer, room)
		if len(payload) > room {
			t.count(func(s *Stats) { s.SendTooLarge++ })
			return transport.ErrDatagramTooLarge
		}
	}
	// audio is sent, and kept, before video; what is video is the base layer until the call layer says
	// more (the upper layers are the first to be dropped, once it does)
	if _, err := route.SendClass(t.route(), l, mux.ClassOf(typ), typ, payload); err != nil {
		if errors.Is(err, mux.ErrDatagramTooLarge) {
			t.count(func(s *Stats) { s.SendTooLarge++ })
			return transport.ErrDatagramTooLarge
		}
		if errors.Is(err, route.ErrNoPath) {
			t.count(func(s *Stats) { s.SendNoPath++ })
		}
		return err
	}
	t.burst.add(t.now())
	return nil
}

func (t *Transport) signal(peer types.PeerID, lossy bool, payload []byte) error {
	if t.cfg.Signals == nil {
		err := errors.New("callnet: no signal port")
		t.refuseSignal("no-port", err)
		return err
	}
	if err := t.cfg.Signals.SendSignal(peer, lossy, payload); err != nil {
		t.refuseSignal("port", err)
		return err
	}
	return nil
}

// refuseSignal keeps why a signal did not leave: a refused path report would otherwise be a
// silent loss, and the broadcaster would never learn the viewer's path is full.
func (t *Transport) refuseSignal(reason string, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stats.SignalRefused++
	if t.stats.SignalReasons == nil {
		t.stats.SignalReasons = map[string]uint64{}
	}
	t.stats.SignalReasons[reason]++
	t.stats.LastSignalError = err.Error()
}

// RegisterFastFrameHandler sets the handler of one kind of inbound frame.
func (t *Transport) RegisterFastFrameHandler(kind transport.Kind, h transport.Handler) {
	t.mu.Lock()
	t.handlers[kind] = h
	t.mu.Unlock()
}

// now is the corrected clock (Config.Now), time.Now without one.
func (t *Transport) now() time.Time {
	if t.cfg.Now != nil {
		return t.cfg.Now()
	}
	return time.Now()
}

// admitRate takes one token from the device's bucket.
func (t *Transport) admitRate(device [32]byte) bool {
	limit := float64(t.cfg.MaxPerSecond)
	if limit <= 0 {
		limit = DefaultMaxPerSecond
	}
	at := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()
	b := t.rate[device]
	if b == nil {
		if len(t.rate) >= maxSources {
			// Forget the device that has been quiet the longest.
			var oldest [32]byte
			var oldestAt time.Time
			first := true
			for d, x := range t.rate {
				if first || x.at.Before(oldestAt) {
					oldest, oldestAt, first = d, x.at, false
				}
			}
			delete(t.rate, oldest)
		}
		b = &bucket{tokens: limit, at: at}
		t.rate[device] = b
	}
	if el := at.Sub(b.at); el > 0 {
		b.tokens = min(limit, b.tokens+limit*el.Seconds())
		b.at = at
	}
	if b.tokens < 1 {
		t.stats.DroppedRate++
		return false
	}
	b.tokens--
	return true
}

// Deliver hands a received datagram to the call layer. Media is dropped before the call layer
// sees it when it arrived on a path kind the route forbids (call_route=relay accepts no media
// from a direct path) or comes from a device the room does not admit.
func (t *Transport) Deliver(in Inbound) {
	if !t.admitRate(in.Device) {
		return
	}
	var kind transport.Kind
	isMedia, isWhisper := false, false
	switch in.Type {
	case frame.DgramCallAudio:
		kind, isMedia = transport.MediaAudio, true
	case frame.DgramCallVideo:
		kind, isMedia = transport.MediaVideo, true
	case frame.DgramCallAuth:
		kind, isMedia = transport.MediaAuth, true
	case frame.DgramCallSignal:
		kind = transport.SignalLossy
	case frame.DgramCallWhisper:
		// a whisper is audio of the call: it obeys the route and the room's admission like media
		// (vwhisper.md §5.1), and has a handler of its own
		isMedia, isWhisper = true, true
	default:
		t.count(func(s *Stats) { s.DroppedUnknown++ })
		return
	}
	if isMedia {
		if k, err := route.Choose(t.route(), map[mux.PathKind]int{in.Path: 1}); err != nil || k != in.Path {
			t.count(func(s *Stats) { s.DroppedRoute++ })
			return
		}
		if t.cfg.Admit != nil && !t.cfg.Admit(in.Device) {
			t.count(func(s *Stats) { s.DroppedAdmit++ })
			return
		}
	}
	if isWhisper {
		t.mu.RLock()
		w := t.whisper
		t.mu.RUnlock()
		if w != nil {
			w(in.Device, in.Payload)
		}
		return
	}
	t.mu.RLock()
	h := t.handlers[kind]
	t.mu.RUnlock()
	if h != nil {
		_ = h(in.Payload, types.PeerID(in.Device))
	}
}

// WhisperDatagramLen is the only size of a whisper datagram (vwhisper.md §5).
const WhisperDatagramLen = 150

// ErrBadWhisper: a whisper datagram of the wrong size.
var ErrBadWhisper = errors.New("callnet: a whisper datagram is exactly 150 bytes")

// SendWhisper sends one whisper datagram to the participant on the path kind call_route allows, and
// on no other: with no such path it is not sent (vwhisper.md §5.1).
func (t *Transport) SendWhisper(to [32]byte, payload []byte) error {
	if len(payload) != WhisperDatagramLen {
		return ErrBadWhisper
	}
	l, ok := t.cfg.Links.Link(to)
	if !ok {
		return ErrNoLink
	}
	if _, err := route.Send(t.route(), l, frame.DgramCallWhisper, payload); err != nil {
		if errors.Is(err, route.ErrNoPath) {
			t.count(func(s *Stats) { s.SendNoPath++ })
		}
		return err
	}
	return nil
}

// SetWhisperHandler sets the receiver of whisper datagrams that passed the route and admission checks.
func (t *Transport) SetWhisperHandler(h func(from [32]byte, payload []byte)) {
	t.mu.Lock()
	t.whisper = h
	t.mu.Unlock()
}

// DeliverSignal hands a verified call/2 signal, as a v1 envelope, to the call layer.
func (t *Transport) DeliverSignal(from [32]byte, v1 []byte) {
	if !t.admitRate(from) {
		return
	}
	t.mu.RLock()
	h := t.handlers[transport.Signal]
	if h == nil {
		h = t.handlers[transport.SignalLossy]
	}
	t.mu.RUnlock()
	if h != nil {
		_ = h(v1, types.PeerID(from))
	}
}

// Relayed reports whether the participant is reached through a relay, so the call layer stretches
// its watchdogs for the extra hop. Under call_route=relay media takes the relay path even when a
// direct session exists (the signalling stream is usually direct): such a peer is relayed too.
// A peer with no relay path is not: media cannot go to it at all. Under call_route=direct a relay
// path carries no media, so the peer is not "relayed"; under Auto it is only when that is the only
// path.
func (t *Transport) Relayed(peer types.PeerID) bool {
	l, ok := t.cfg.Links.Link(peer)
	if !ok {
		return false
	}
	kinds := route.Kinds(l, t.route())
	switch t.route() {
	case route.Direct:
		return false
	case route.Relay:
		return kinds[mux.PathRelay] > 0
	}
	return route.OnlyRelayed(kinds)
}

// DirectLink reports whether the call layer should not ask for a connection to the peer. Under
// call_route=relay no direct path is wanted, so any live session counts: the call layer must not
// dial the participant directly.
func (t *Transport) DirectLink(peer types.PeerID) bool {
	l, ok := t.cfg.Links.Link(peer)
	if !ok {
		return false
	}
	kinds := route.Kinds(l, t.route())
	if t.route() == route.Relay {
		return kinds[mux.PathDirect]+kinds[mux.PathRelay] > 0
	}
	return kinds[mux.PathDirect] > 0
}

// Stats returns the counters.
func (t *Transport) Stats() Stats {
	t.mu.RLock()
	defer t.mu.RUnlock()
	s := t.stats
	if len(s.SignalReasons) > 0 {
		s.SignalReasons = make(map[string]uint64, len(t.stats.SignalReasons))
		for k, v := range t.stats.SignalReasons {
			s.SignalReasons[k] = v
		}
	}
	return s
}

// LinkDrops implements transport.DropCounter.
func (t *Transport) LinkDrops() transport.LinkDrops {
	d := transport.LinkDrops{Rate: t.Stats().DroppedRate}
	if t.cfg.Drops != nil {
		d.Port, d.Session, d.Carrier = t.cfg.Drops()
	}
	return d
}

// tellingPath is a link that tells of its path (*mux.Session does).
type tellingPath interface {
	LinkInfo() (mux.LinkInfo, bool)
	ActivePath() (uint64, mux.PathKind, bool)
}

func (t *Transport) tellingLink(peer types.PeerID) (tellingPath, bool) {
	if t.cfg.Links == nil {
		return nil, false
	}
	l, ok := t.cfg.Links.Link(peer)
	if !ok {
		return nil, false
	}
	p, ok := l.(tellingPath)
	return p, ok
}

func pathKindName(k mux.PathKind) string {
	if k == mux.PathRelay {
		return "relay"
	}
	return "direct"
}

// PathInfo implements transport.PathTeller.
func (t *Transport) PathInfo(peer types.PeerID) (transport.PathInfo, bool) {
	l, ok := t.tellingLink(peer)
	if !ok {
		return transport.PathInfo{}, false
	}
	i, ok := l.LinkInfo()
	if !ok {
		return transport.PathInfo{}, false
	}
	return transport.PathInfo{
		ID: i.PathID, Kind: pathKindName(i.Kind), RTT: i.RTT, MinRTT: i.MinRTT,
		HasCarrier: i.HasCarrier, CwndBytes: i.Carrier.CwndBytes, InflightBytes: i.Carrier.InflightBytes,
		QuicLost: i.Carrier.LostPackets, CarrierRTT: i.Carrier.RTT,
		Queue: i.Queue, QueuePeak: i.QueuePeak, DropFull: i.Loss.QueueFull, DropAged: i.Loss.Aged, DropRecv: i.Loss.RecvFull,
		Carrier: i.CarrierName,
	}, true
}

// PathRTT implements transport.PathTimer.
func (t *Transport) PathRTT(peer types.PeerID) (time.Duration, bool) {
	l, ok := t.tellingLink(peer)
	if !ok {
		return 0, false
	}
	r, ok := l.(interface{ PathRTT() (time.Duration, bool) })
	if !ok {
		return 0, false
	}
	return r.PathRTT()
}

var _ transport.PathTimer = (*Transport)(nil)

// ActivePath implements transport.PathTeller: the path the call's media takes. The call's route
// picks its kind; the path's ID is the session's active one when that is of the kind, else 0.
func (t *Transport) ActivePath(peer types.PeerID) (uint64, string, bool) {
	l, ok := t.tellingLink(peer)
	if !ok {
		return 0, "", false
	}
	id, kind, ok := l.ActivePath()
	if !ok {
		return 0, "", false
	}
	if rl, isLink := l.(route.Link); isLink {
		if media, err := route.Choose(t.route(), rl.PathKinds()); err == nil && media != kind {
			return 0, pathKindName(media), true
		}
	}
	return id, pathKindName(kind), true
}

// burstWindow is what a burst is measured in.
const burstWindow = 10 * time.Millisecond

// burstMeter keeps the most media datagrams sent within one window. Atomics only, as it is asked
// on every packet: two senders crossing a window's edge may miscount a datagram, which a gauge
// can bear.
type burstMeter struct {
	slot, count, peak atomic.Int64
}

func (b *burstMeter) add(now time.Time) {
	slot := now.UnixNano() / int64(burstWindow)
	if b.slot.Swap(slot) != slot {
		b.count.Store(0)
	}
	n := b.count.Add(1)
	for {
		was := b.peak.Load()
		if n <= was || b.peak.CompareAndSwap(was, n) {
			return
		}
	}
}

// TakeBurstPeak implements transport.BurstMeter.
func (t *Transport) TakeBurstPeak() int { return int(t.burst.peak.Swap(0)) }

// PortQueue implements transport.PortGauge.
func (t *Transport) PortQueue() (now, peak int) {
	if t.cfg.PortQueue == nil {
		return 0, 0
	}
	return t.cfg.PortQueue()
}

// ClockCorrection implements transport.ClockCorrector.
func (t *Transport) ClockCorrection() time.Duration {
	return t.now().Sub(time.Now())
}
