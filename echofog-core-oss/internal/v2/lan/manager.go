package lan

import (
	"encoding/hex"
	"net/netip"
	"sync"
	"time"
)

// Mode is the network.lan_discovery setting (§8.1).
type Mode string

const (
	ModeAuto Mode = "auto"
	ModeOn   Mode = "on"
	ModeOff  Mode = "off"
)

// ParseMode maps the stored string: an absent field means auto, an unknown value means off (§8.1).
func ParseMode(s string, present bool) Mode {
	if !present {
		return ModeAuto
	}
	switch Mode(s) {
	case ModeAuto, ModeOn, ModeOff:
		return Mode(s)
	}
	return ModeOff
}

// Settings are the inputs of the switch of §8.
type Settings struct {
	Mode Mode
	// Anonymous is network.anonymous tor|relay or visibility anonymous: a hard off.
	Anonymous bool
	// Strict is the strict / kill-switch mode: a hard off.
	Strict bool
	// Proxy is SOCKS5/Tor for own traffic: off unless Mode is on.
	Proxy bool
	// FullTunnel is a full-tunnel VPN: auto is off, on keeps the real interface.
	FullTunnel bool
}

// NetworkKind is what the OS says about a network.
type NetworkKind uint8

const (
	NetworkUnknown NetworkKind = iota
	NetworkPrivate
	NetworkPublic
)

// IfaceInfo is a candidate interface offered by a Transport.
type IfaceInfo struct {
	Iface
	// Link is the OS interface the entry belongs to (IPv4 and IPv6 of one interface share it); 0 means Index.
	Link         int
	Name         string
	Up           bool
	Loopback     bool
	PointToPoint bool
	Tunnel       bool
	Virtual      bool
	Network      NetworkKind
}

func (i IfaceInfo) link() int {
	if i.Link != 0 {
		return i.Link
	}
	return i.Index
}

// Datagram is one received datagram.
type Datagram struct {
	From    netip.AddrPort
	Unicast bool
	Data    []byte
}

// Conn is the sockets of one interface: the multicast listener and the beacon socket.
type Conn interface {
	// Send transmits o from the beacon socket (§4.4).
	Send(o Out) error
	// SetHandler registers the receive callback; it may be called from other goroutines.
	SetHandler(func(Datagram))
	// Rotate opens a new beacon socket for a new epoch and keeps the old one for 60 s (§4.1).
	Rotate() error
	Close() error
}

// Transport opens sockets.
type Transport interface {
	// Interfaces lists candidates, the preferred first.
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
	// After runs f after d. Nil uses time.AfterFunc.
	After func(d time.Duration, f func())
	// Asked answers "find friends on this network?" for a network name (§8); nil means never asked.
	Asked func(name string) (allowed, answered bool)
	// OnState is called when the state changes.
	OnState func(State)
}

type openConn struct {
	ifc   IfaceInfo
	conn  Conn
	epoch uint64
}

// Manager drives an Engine over a Transport and enforces the switch of §8. Tick is called once per
// beacon tick; it is the only place sockets are opened or closed.
type Manager struct {
	cfg ManagerConfig

	mu    sync.Mutex
	conns map[int]*openConn // by link
	state State
}

// NewManager returns a manager. Nothing is opened until the first Tick allows it.
func NewManager(cfg ManagerConfig) *Manager {
	if cfg.After == nil {
		cfg.After = func(d time.Duration, f func()) { time.AfterFunc(d, f) }
	}
	return &Manager{cfg: cfg, conns: map[int]*openConn{}, state: State{State: "off"}}
}

// State returns the current state.
func (m *Manager) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *Manager) setState(s State) {
	if s == m.state {
		return
	}
	m.state = s
	if m.cfg.OnState != nil {
		m.cfg.OnState(s)
	}
}

// Close closes every socket and wipes the engine.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closeAllLocked()
	m.mu.Unlock()
	m.cfg.Engine.Reset()
}

func (m *Manager) closeAllLocked() {
	for k, c := range m.conns {
		_ = c.conn.Close()
		delete(m.conns, k)
	}
}

// allowed applies the switch of §8 to one interface.
func (m *Manager) allowed(st Settings, ifc IfaceInfo) bool {
	if !ifc.Up || ifc.Loopback || ifc.PointToPoint || ifc.Tunnel || ifc.Virtual || !ifc.Addr.IsValid() {
		return false
	}
	switch st.Mode {
	case ModeOn:
		return true
	case ModeAuto:
		switch ifc.Network {
		case NetworkPrivate:
			return true
		case NetworkPublic:
			return false
		}
		if m.cfg.Asked != nil {
			ok, answered := m.cfg.Asked(ifc.Name)
			return answered && ok
		}
	}
	return false
}

// Tick evaluates the switch, opens or closes sockets, sends the beacons of this tick and sweeps.
func (m *Manager) Tick() {
	st := m.cfg.Settings()
	m.mu.Lock()
	// §8 hard-off and off modes: nothing opens, everything open closes and the keys are wiped, in this tick.
	switch {
	case st.Anonymous || st.Strict:
		m.shutdownLocked(State{"locked", reasonOf(st)})
		return
	case st.Mode == ModeOff:
		m.shutdownLocked(State{"off", "user"})
		return
	case st.Mode != ModeOn && st.Proxy:
		m.shutdownLocked(State{"off", "proxy"})
		return
	case st.Mode != ModeOn && st.FullTunnel:
		m.shutdownLocked(State{"off", "tunnel"})
		return
	}
	if !m.cfg.Engine.HasDevices() {
		m.shutdownLocked(State{"off", "no contacts"})
		return
	}
	cands, err := m.cfg.Transport.Interfaces()
	if err != nil {
		m.shutdownLocked(State{"unavailable", "interfaces"})
		return
	}
	want := map[int]IfaceInfo{}
	var order []int
	links := map[int]bool{}
	for _, ifc := range cands {
		if !m.allowed(st, ifc) {
			continue
		}
		if !links[ifc.link()] {
			if len(links) >= MaxInterfaces {
				continue
			}
			links[ifc.link()] = true
		}
		want[ifc.Index] = ifc
		order = append(order, ifc.Index)
	}
	// close what is no longer wanted
	for idx, c := range m.conns {
		if _, ok := want[idx]; !ok {
			_ = c.conn.Close()
			delete(m.conns, idx)
		}
	}
	failed := 0
	epoch := Epoch(m.cfg.Engine.now())
	for _, idx := range order {
		ifc := want[idx]
		c, open := m.conns[idx]
		if !open {
			conn, err := m.cfg.Transport.Open(ifc)
			if err != nil {
				failed++ // silent degradation: this interface stays off (§8)
				continue
			}
			c = &openConn{ifc: ifc, conn: conn, epoch: epoch}
			m.conns[idx] = c
			conn.SetHandler(m.handler(c))
		} else if c.epoch != epoch {
			if err := c.conn.Rotate(); err == nil {
				c.epoch = epoch
			}
		}
	}
	switch {
	case len(m.conns) > 0:
		m.setState(State{"on", ""})
	case failed > 0:
		m.setState(State{"unavailable", "socket"})
	default:
		m.setState(State{"off", "no network"})
	}
	conns := make([]*openConn, 0, len(m.conns))
	for _, c := range m.conns {
		conns = append(conns, c)
	}
	m.mu.Unlock()

	for _, c := range conns {
		for _, o := range m.cfg.Engine.Beacons(c.ifc.Iface) {
			m.send(c, o)
		}
	}
	for _, ev := range m.cfg.Engine.Sweep() {
		m.emit(ev)
	}
}

// shutdownLocked closes everything, wipes the engine and unlocks m.mu (it is called with the lock held and returns from Tick).
func (m *Manager) shutdownLocked(s State) {
	m.closeAllLocked()
	m.setState(s)
	m.mu.Unlock()
	m.cfg.Engine.Reset()
}

func reasonOf(st Settings) string {
	if st.Strict {
		return "strict"
	}
	return "anonymous"
}

func (m *Manager) send(c *openConn, o Out) {
	do := func() { _ = c.conn.Send(o) }
	if o.Delay <= 0 {
		do()
		return
	}
	m.cfg.After(o.Delay, do)
}

func (m *Manager) emit(ev Event) {
	if m.cfg.Sink != nil {
		m.cfg.Sink(ev)
	}
}

func (m *Manager) handler(c *openConn) func(Datagram) {
	return func(d Datagram) {
		res := m.cfg.Engine.Receive(c.ifc.Iface, d.From, d.Unicast, d.Data)
		for _, o := range res.Out {
			m.send(c, o)
		}
		for _, ev := range res.Events {
			m.emit(ev)
		}
	}
}

// PublicEvent is what leaves the process: no address, port, tag or nonce (§8.1).
type PublicEvent struct {
	Name   string // lan.nearby
	Device string // hex device id
	On     bool
}

// ToPublic maps an engine event to the event the node publishes. The dial request is internal.
func ToPublic(e Event) (PublicEvent, bool) {
	switch e.Kind {
	case EventNearbyOn:
		return PublicEvent{Name: "lan.nearby", Device: hex.EncodeToString(e.Device[:]), On: true}, true
	case EventNearbyOff:
		return PublicEvent{Name: "lan.nearby", Device: hex.EncodeToString(e.Device[:]), On: false}, true
	}
	return PublicEvent{}, false
}
