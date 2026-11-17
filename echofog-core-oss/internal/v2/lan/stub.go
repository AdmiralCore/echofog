package lan

import (
	"errors"
	"io"
	"net/netip"
	"time"
)

// Stubs of the red commit: signatures only, no behaviour.

var errStub = errors.New("lan: not implemented")

func DerivePair(dh, hsA, hsB []byte) [32]byte      { return [32]byte{} }
func TagKey(pair [32]byte, epoch uint64) [32]byte  { return [32]byte{} }
func SealKey(pair [32]byte, epoch uint64) [32]byte { return [32]byte{} }
func Dir(sender, receiver []byte) byte             { return 0 }
func Epoch(t time.Time) uint64                     { return 0 }
func BeaconTag(tagKey [32]byte, dir byte, src16 [16]byte, n [16]byte) [8]byte {
	return [8]byte{}
}
func AssembleBeacon(n [16]byte, slots [SlotsPerBeacon][8]byte, pad [16]byte) [PacketLen]byte {
	return [PacketLen]byte{}
}

// Packet kinds (inside HMAC/AEAD inputs only, §3.1).
const (
	KindBeacon byte = 0x42
	KindProbe  byte = 0x50
	KindAck    byte = 0x41
)

func SealPacket(kind, dir byte, tagKey, sealKey [32]byte, hsS, hsR []byte, n2 [16]byte, plain [56]byte) [PacketLen]byte {
	return [PacketLen]byte{}
}
func OpenPacket(kind, dir byte, tagKey, sealKey [32]byte, hsS, hsR []byte, pkt []byte) ([56]byte, bool) {
	return [56]byte{}, false
}
func Interval(r io.Reader, boosted bool) time.Duration { return 0 }
func Digits(binding []byte) string                     { return "" }

// Engine is the sans-IO core.
type Engine struct{ cfg Config }

func NewEngine(cfg Config) (*Engine, error) { return &Engine{cfg: cfg}, nil }
func (e *Engine) Beacons(ifc Iface) []Out   { return nil }
func (e *Engine) Receive(ifc Iface, from netip.AddrPort, unicast bool, data []byte) Result {
	return Result{}
}
func (e *Engine) Sweep() []Event { return nil }
func (e *Engine) Stats() Stats   { return Stats{} }
func (e *Engine) Close()         {}

// ---- Manager (§8) ----

// Mode is the network.lan_discovery setting (§8.1).
type Mode string

const (
	ModeAuto Mode = "auto"
	ModeOn   Mode = "on"
	ModeOff  Mode = "off"
)

// ParseMode maps the stored string: absent means auto, an unknown value means off (§8.1).
func ParseMode(s string, present bool) Mode { return "" }

// Settings are the inputs of the switch of §8.
type Settings struct {
	Mode       Mode
	Anonymous  bool // network.anonymous tor|relay or visibility anonymous
	Strict     bool
	Proxy      bool
	FullTunnel bool
}

// IfaceInfo is a candidate interface offered by a Transport.
type IfaceInfo struct {
	Iface
	Name         string
	Up           bool
	Loopback     bool
	PointToPoint bool
	Tunnel       bool
	Virtual      bool
	// Network is what the OS says about the network: unknown, private or public.
	Network NetworkKind
}

type NetworkKind uint8

const (
	NetworkUnknown NetworkKind = iota
	NetworkPrivate
	NetworkPublic
)

// Datagram is one received datagram.
type Datagram struct {
	From    netip.AddrPort
	Unicast bool
	Data    []byte
}

// Conn is the sockets of one interface: the multicast listener and the beacon socket.
type Conn interface {
	Send(o Out) error
	// SetHandler registers the receive callback; it may be called from other goroutines.
	SetHandler(func(Datagram))
	// Rotate opens a new beacon socket for a new epoch and keeps the old one for 60 s (§4.1).
	Rotate() error
	BeaconAddr() netip.AddrPort
	Close() error
}

// Transport opens sockets.
type Transport interface {
	Interfaces() ([]IfaceInfo, error)
	Open(ifc IfaceInfo) (Conn, error)
}

// State is what the status call reports (§8.1).
type State struct {
	State  string // on, off, locked, unavailable
	Reason string
}

// ManagerConfig wires a Manager.
type ManagerConfig struct {
	Engine    *Engine
	Transport Transport
	Settings  func() Settings
	Sink      func(Event)
	// After runs f after d (tests inject a synchronous one).
	After func(d time.Duration, f func())
	// Asked answers "find friends on this network?" for a network name; nil means not asked yet.
	Asked func(name string) (allowed, answered bool)
}

type Manager struct{ cfg ManagerConfig }

func NewManager(cfg ManagerConfig) *Manager { return &Manager{cfg: cfg} }

// Tick evaluates the switch, opens or closes sockets, sends the beacons of this tick and sweeps.
func (m *Manager) Tick() {}

// State returns the current state.
func (m *Manager) State() State { return State{} }
func (m *Manager) Close()       {}

// PublicEvent is what leaves the process: no address, port, tag or nonce (§8.1).
type PublicEvent struct {
	Name   string // lan.nearby, lan.path, lan.state
	Device string // hex device id
	On     bool
	Local  bool
	State  string
	Reason string
}

func ToPublic(e Event) (PublicEvent, bool) { return PublicEvent{}, false }

// ---- Meeting (§11.2) ----

type PassRevoker interface {
	RevokeContact(node [32]byte) error
}
type ContactCommitter interface {
	Commit(node [32]byte) error
	Remove(node [32]byte)
}
type MeetingConfig struct {
	Now      func() time.Time
	Revoker  PassRevoker
	Contacts ContactCommitter
	Timeout  time.Duration
}
type Meeting struct{ cfg MeetingConfig }

func NewMeeting(cfg MeetingConfig) *Meeting                   { return &Meeting{cfg: cfg} }
func (m *Meeting) Begin(node [32]byte, binding []byte) string { return "" }
func (m *Meeting) Confirm(node [32]byte) error                { return errStub }
func (m *Meeting) Decline(node [32]byte)                      {}
func (m *Meeting) Sweep() int                                 { return 0 }
func (m *Meeting) Pending() int                               { return 0 }

func (e *Engine) cachedKeys() int { return -1 }
