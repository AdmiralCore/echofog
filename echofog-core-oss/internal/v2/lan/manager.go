package lan

import (
	"encoding/hex"
	"net/netip"
	"slices"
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
	// NetID identifies the network the interface is on, so that the user can mark it as their own; "" when it
	// cannot be told apart from others.
	NetID string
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
	// LocalPort is the local port the datagram arrived on (0: unknown).
	LocalPort uint16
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
	// Own says whether the user marked the network with this identifier as their own (§8); nil means none is.
	Own func(netID string) bool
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
	conns map[int]*openConn // by interface entry (Index)
	state State
	cbs   []State // state changes to report once m.mu is released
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
	m.cbs = append(m.cbs, s)
}

// flush reports the recorded state changes; it must be called without m.mu.
func (m *Manager) flush() {
	m.mu.Lock()
	cbs := m.cbs
	m.cbs = nil
	m.mu.Unlock()
	if m.cfg.OnState != nil {
		for _, s := range cbs {
			m.cfg.OnState(s)
		}
	}
}

// Close closes every socket and wipes the engine.
func (m *Manager) Close() {
	m.mu.Lock()
	cl := m.takeAllLocked()
	m.mu.Unlock()
	closeConns(cl)
	m.cfg.Engine.Reset()
}

// takeAllLocked removes every connection and returns it; the caller closes them after releasing m.mu, because
// Close waits for the reader goroutines, which may be inside a callback that needs m.mu.
func (m *Manager) takeAllLocked() []Conn {
	var out []Conn
	for k, c := range m.conns {
		out = append(out, c.conn)
		delete(m.conns, k)
	}
	return out
}

func closeConns(cl []Conn) {
	for _, c := range cl {
		_ = c.Close()
	}
}

// hardOff reads the settings now: a flip to anonymous, strict or off takes effect on the next datagram, not
// at the next tick (§8).
func (m *Manager) hardOff() bool {
	st := m.cfg.Settings()
	return st.Anonymous || st.Strict || st.Mode == ModeOff
}

// Poke runs a tick now: the app calls it when a setting changed, so sockets close within the same second.
func (m *Manager) Poke() { m.Tick() }

// usable says whether discovery could run on the interface at all.
func usable(ifc IfaceInfo) bool {
	return ifc.Up && !ifc.Loopback && !ifc.PointToPoint && !ifc.Tunnel && !ifc.Virtual && ifc.Addr.IsValid()
}

// allowed applies the switch of §8 to one interface. In auto mode only a network the user marked gets anything.
func (m *Manager) allowed(st Settings, ifc IfaceInfo) bool {
	if !usable(ifc) {
		return false
	}
	switch st.Mode {
	case ModeOn:
		return true
	case ModeAuto:
		return ifc.Network != NetworkPublic && ifc.NetID != "" && m.cfg.Own != nil && m.cfg.Own(ifc.NetID)
	}
	return false
}

// Networks lists the identifiers of the networks this computer is on now, whatever the switch says: what the user
// can mark. It opens and sends nothing of the feature.
func (m *Manager) Networks() []string {
	cands, err := m.cfg.Transport.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	for _, ifc := range cands {
		if usable(ifc) && ifc.NetID != "" && !slices.Contains(out, ifc.NetID) {
			out = append(out, ifc.NetID)
		}
	}
	return out
}

// MarkedInterfaces lists the interfaces the feature runs on now whose network the user marked (§5.3).
func (m *Manager) MarkedInterfaces() []IfaceInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []IfaceInfo
	for _, c := range m.conns {
		if c.ifc.Network != NetworkPublic && c.ifc.NetID != "" && m.cfg.Own != nil && m.cfg.Own(c.ifc.NetID) {
			out = append(out, c.ifc)
		}
	}
	return out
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
	unmarked := false
	for _, ifc := range cands {
		if !m.allowed(st, ifc) {
			unmarked = unmarked || st.Mode == ModeAuto && usable(ifc)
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
	// close what is no longer wanted, or whose address changed (a renewed lease or a new link-local address
	// would leave the tag, the bound socket and the on-link test on a dead address)
	var stale []Conn
	for idx, c := range m.conns {
		if w, ok := want[idx]; !ok || !sameIface(c.ifc, w) {
			stale = append(stale, c.conn)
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
			if err := c.conn.Rotate(); err != nil {
				// a socket that cannot rotate would keep one port across epochs (§6.3): reopen it next tick
				stale = append(stale, c.conn)
				delete(m.conns, idx)
			} else {
				c.epoch = epoch
			}
		}
	}
	switch {
	case len(m.conns) > 0:
		m.setState(State{"on", ""})
	case failed > 0:
		m.setState(State{"unavailable", "socket"})
	case unmarked:
		m.setState(State{"off", "unmarked"})
	default:
		m.setState(State{"off", "no network"})
	}
	conns := make([]*openConn, 0, len(m.conns))
	for _, c := range m.conns {
		conns = append(conns, c)
	}
	m.mu.Unlock()
	closeConns(stale)
	m.flush()

	for _, c := range conns {
		if m.hardOff() {
			break
		}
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
	cl := m.takeAllLocked()
	m.setState(s)
	m.mu.Unlock()
	closeConns(cl)
	m.cfg.Engine.Reset()
	m.flush()
}

func reasonOf(st Settings) string {
	if st.Strict {
		return "strict"
	}
	return "anonymous"
}

func (m *Manager) send(c *openConn, o Out) {
	do := func() {
		if !m.hardOff() {
			_ = c.conn.Send(o)
		}
	}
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
		if m.hardOff() {
			return
		}
		res := m.cfg.Engine.Receive(c.ifc.Iface, d.From, d.Unicast, d.Data)
		for _, o := range res.Out {
			o.ViaPort = d.LocalPort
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

func sameIface(a, b IfaceInfo) bool {
	if a.Addr != b.Addr || a.Zone != b.Zone || len(a.Prefixes) != len(b.Prefixes) {
		return false
	}
	for i := range a.Prefixes {
		if a.Prefixes[i] != b.Prefixes[i] {
			return false
		}
	}
	return true
}
