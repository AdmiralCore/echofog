package node

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/v2/lan"
	v2rt "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/pkg/events"
)

// Nearby contacts (docs/protocol/v2/auto-lan.md §8): the switch "find friends on this network". The
// choice is saved at once and read by the running feature on its next tick; an anonymous mode that is
// saved or running is a hard off that no choice overrides.

// LANStatus is the setting and what it does now. No address, port or key is in it.
type LANStatus struct {
	// Mode is the saved choice: "auto" (the default), "on" or "off".
	Mode string `json:"mode"`
	// State is "on", "off", "locked" or "unavailable" (protocol 1, or the feature did not start).
	State string `json:"state"`
	// Locked says why the switch is a hard off: "anonymous". "" when it is not.
	Locked string `json:"locked,omitempty"`
	// Nearby lists the contacts (hex node IDs) whose device answered on this network now.
	Nearby []string `json:"nearby"`
	// OverLAN lists the contacts with a live session that goes over this network now. Seen nearby is not enough.
	OverLAN []string `json:"overLan"`
	// Network says whether the network this computer is on is marked as the user's own: "own", "other", or ""
	// when it cannot be told apart from other networks and so cannot be marked.
	Network string `json:"network,omitempty"`
	// Outside counts the live sessions to devices that are not on this network: 0 means no way out.
	Outside int `json:"outside"`
}

const lanTopic = "lan:nearby"

// lanState is what the facade keeps of the feature across a restart of the runtime.
type lanState struct {
	mu     sync.Mutex
	near   map[string]bool // hex device IDs seen nearby now
	cached lan.Settings
	at     time.Time
	own    map[string]bool // the marked networks, read with cached
	// here lists the networks of this computer in place of the running feature (tests).
	here func() []string
	// net and vpn are the v2 backends the feature reads from its own goroutine; the facade's backends field is
	// written by AttachV2 and AttachV2VPN without a lock, so they are published here.
	net atomic.Pointer[v2NetBackend]
	vpn atomic.Pointer[v2VPNBackend]
}

func lanModeValid(m string) bool { return m == "auto" || m == "on" || m == "off" }

// lanSaved reads the saved choice and the privacy settings that lock it.
func (n *NodeApi) lanSaved() (mode string, anon, proxy bool) {
	mode = "auto"
	if n.node == nil || n.node.Cfg == nil {
		return mode, false, false
	}
	cfg := n.node.Cfg
	anon, proxy = cfg.Network.Anonymous != "", cfg.Network.Proxy != ""
	settingsMu.Lock()
	raw, err := os.ReadFile(settingsPath(cfg))
	settingsMu.Unlock()
	if err == nil {
		var p persistedSettings
		if json.Unmarshal(raw, &p) == nil {
			if lanModeValid(p.LANDiscovery) {
				mode = p.LANDiscovery
			}
			if p.AnonSet {
				anon = p.Anonymous != ""
			}
			if p.ProxySet {
				proxy = p.Proxy != ""
			}
		}
	}
	return mode, anon, proxy
}

// v2net is the protocol 2 network backend, also when the VPN wraps it.
func (n *NodeApi) v2net() *v2NetBackend { return n.lan.net.Load() }

// torRunning says whether the running node goes out through Tor.
func (n *NodeApi) torRunning() bool {
	st, ok := n.v2net().NetStatus()
	return ok && st.Tor
}

// wholeRunning says whether the whole-computer mode with its kill switch is on or holding the computer: the
// strict mode and a full tunnel of auto-lan.md section 8.
func (n *NodeApi) wholeRunning() bool {
	b := n.lan.vpn.Load()
	return b != nil && b.KillSwitchOn()
}

// relayOnly says that the user connects through relays only, behind a proxy or not: nothing of the feature runs then.
func (n *NodeApi) relayOnly() bool {
	s := n.currentV2()
	return s != nil && s.rt != nil && s.rt.RelayOnlyChosen()
}

// lanSettings is the switch the feature reads on every tick and datagram. The anonymous mode counts when it
// is saved or running (a saved flip to Tor locks before the restart that applies it).
func (n *NodeApi) lanSettings() lan.Settings {
	n.lan.mu.Lock()
	defer n.lan.mu.Unlock()
	if !n.lan.at.IsZero() && time.Since(n.lan.at) < 2*time.Second {
		return n.lan.cached
	}
	mode, anon, proxy := n.lanSaved()
	n.lan.own = map[string]bool{}
	for _, id := range n.lanMarked() {
		n.lan.own[id] = true
	}
	n.lan.cached = lan.Settings{Mode: lan.ParseMode(mode, true), Anonymous: anon || n.torRunning(), Proxy: proxy,
		Strict: n.wholeRunning(), FullTunnel: n.wholeRunning()}
	n.lan.at = time.Now()
	return n.lan.cached
}

// maxLANNetworks bounds the marked networks kept; the oldest mark goes first.
const maxLANNetworks = 32

// lanMarked reads the saved marks.
func (n *NodeApi) lanMarked() []string {
	if n.node == nil || n.node.Cfg == nil {
		return nil
	}
	settingsMu.Lock()
	raw, err := os.ReadFile(settingsPath(n.node.Cfg))
	settingsMu.Unlock()
	var p persistedSettings
	if err != nil || json.Unmarshal(raw, &p) != nil {
		return nil
	}
	return p.LANNetworks
}

// lanOwn says whether the feature may run on the network with this identifier.
func (n *NodeApi) lanOwn(id string) bool {
	n.lanSettings() // reads the marks anew when they are stale
	n.lan.mu.Lock()
	defer n.lan.mu.Unlock()
	return n.lan.own[id]
}

// lanHere lists the identifiers of the networks this computer is on now.
func (n *NodeApi) lanHere() []string {
	if n.lan.here != nil {
		return n.lan.here()
	}
	if s := n.currentV2(); s != nil && s.lan != nil {
		return s.lan.Networks()
	}
	return nil
}

// lanNetworkState is LANStatus.Network.
func (n *NodeApi) lanNetworkState() string {
	state := ""
	for _, id := range n.lanHere() {
		if n.lanOwn(id) {
			return "own"
		}
		state = "other"
	}
	return state
}

// SetLANNetwork marks the network this computer is on as the user's own, or takes the mark back. It applies at once.
func (n *NodeApi) SetLANNetwork(own bool) error {
	if n.node == nil || n.node.Cfg == nil || !n.node.Cfg.IsV2() {
		return &v2UserError{Msg: "Поиск друзей в локальной сети есть только в протоколе 2"}
	}
	here := n.lanHere()
	if len(here) == 0 {
		return &v2UserError{Msg: "Эту сеть не удаётся отличить от других, поэтому отметить её нельзя"}
	}
	settingsMu.Lock()
	err := saveSettingsLocked(n.node.Cfg, func(p *persistedSettings) {
		p.LANNetworks = slices.DeleteFunc(p.LANNetworks, func(id string) bool { return slices.Contains(here, id) })
		if own {
			p.LANNetworks = append(p.LANNetworks, here...)
			if over := len(p.LANNetworks) - maxLANNetworks; over > 0 {
				p.LANNetworks = p.LANNetworks[over:]
			}
		}
	})
	settingsMu.Unlock()
	if err != nil {
		return err
	}
	n.lanRefresh()
	return nil
}

// lanRefresh drops the cached switch: the next read goes to the saved settings.
func (n *NodeApi) lanRefresh() {
	n.lan.mu.Lock()
	n.lan.at = time.Time{}
	n.lan.mu.Unlock()
	if s := n.currentV2(); s != nil && s.lan != nil {
		s.lan.Poke()
	}
}

func (n *NodeApi) currentV2() *v2Stack {
	n.v2l.Lock()
	defer n.v2l.Unlock()
	return n.v2s
}

// GetLANDiscovery reports the switch of nearby contacts.
func (n *NodeApi) GetLANDiscovery() (LANStatus, error) {
	st := LANStatus{Mode: "auto", State: "unavailable", Nearby: []string{}, OverLAN: []string{}}
	if n.node == nil || n.node.Cfg == nil || !n.node.Cfg.IsV2() {
		return st, nil
	}
	mode, anon, _ := n.lanSaved()
	st.Mode, st.State = mode, "off"
	if s := n.currentV2(); s != nil && s.lan != nil {
		st.State = s.lan.State().State
		st.Nearby = n.lanNearbyNodes(s)
		if s.rt != nil {
			st.OverLAN = lanContactsOf(s, lanSessionDevices(s.rt.Status().Sessions))
		}
	}
	st.Outside = n.lanOutside()
	st.Network = n.lanNetworkState()
	switch {
	case anon || n.torRunning():
		st.State, st.Locked = "locked", "anonymous"
		st.Nearby, st.OverLAN = []string{}, []string{}
	case n.wholeRunning():
		st.State, st.Locked = "locked", "strict"
		st.Nearby, st.OverLAN = []string{}, []string{}
	case n.relayOnly():
		st.State, st.Locked = "locked", "relay"
		st.Nearby, st.OverLAN = []string{}, []string{}
	}
	return st, nil
}

// SetLANDiscovery saves the switch ("auto", "on" or "off"). It applies at once.
func (n *NodeApi) SetLANDiscovery(mode string) error {
	mode = strings.TrimSpace(mode)
	if n.node == nil || n.node.Cfg == nil || !n.node.Cfg.IsV2() {
		return &v2UserError{Msg: "Поиск друзей в локальной сети есть только в протоколе 2"}
	}
	if !lanModeValid(mode) {
		return &v2UserError{Msg: "Режим поиска друзей: auto, on или off"}
	}
	settingsMu.Lock()
	err := saveSettingsLocked(n.node.Cfg, func(p *persistedSettings) { p.LANDiscovery = mode })
	settingsMu.Unlock()
	if err != nil {
		return err
	}
	n.lanRefresh()
	return nil
}

// lanNearbyNodes maps the devices seen nearby to the contacts they belong to.
func (n *NodeApi) lanNearbyNodes(s *v2Stack) []string {
	n.lan.mu.Lock()
	near := make(map[string]bool, len(n.lan.near))
	for d := range n.lan.near {
		near[d] = true
	}
	n.lan.mu.Unlock()
	return lanContactsOf(s, near)
}

// lanSessionDevices lists the devices (hex) whose session sends over a marked network now.
func lanSessionDevices(sessions []v2rt.SessionStatus) map[string]bool {
	out := map[string]bool{}
	for _, ss := range sessions {
		if ss.Via == v2rt.ViaLAN {
			out[hex.EncodeToString(ss.Device[:])] = true
		}
	}
	return out
}

// lanContactsOf maps devices to the contacts they belong to.
func lanContactsOf(s *v2Stack, near map[string]bool) []string {
	out := []string{}
	if len(near) == 0 || s.ap == nil || s.rt == nil {
		return out
	}
	cs, err := s.ap.Contacts()
	if err != nil {
		return out
	}
	for _, c := range cs {
		nb, err := hex.DecodeString(c.Node)
		if err != nil || len(nb) != 32 {
			continue
		}
		ds, _ := s.rt.Devices(context.Background(), v2rt.NodeID(nb))
		for _, d := range ds {
			if near[hex.EncodeToString(d[:])] {
				out = append(out, c.Node)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

// lanSink keeps the nearby set and tells the UI.
func (n *NodeApi) lanSink(ev lan.PublicEvent) {
	n.lan.mu.Lock()
	if n.lan.near == nil {
		n.lan.near = map[string]bool{}
	}
	if ev.On {
		n.lan.near[ev.Device] = true
	} else {
		delete(n.lan.near, ev.Device)
	}
	n.lan.mu.Unlock()
	if n.node != nil && n.node.EventBus != nil {
		n.node.EventBus.Emit(lanTopic, map[string]any{"device": ev.Device, "on": ev.On})
	}
}

// startLAN starts the feature over the running stack. A failure leaves it off: the messenger works without it.
func (n *NodeApi) startLAN(s *v2Stack) {
	if s.rt == nil || s.ap == nil {
		return
	}
	l, err := s.rt.StartLAN(n.lanOptions(s))
	if err != nil {
		if n.Logger != nil {
			n.Logger.Warn("nearby contacts are off", "err", err)
		}
		return
	}
	s.lan = l
}

// lanOptions are what the application gives the feature.
func (n *NodeApi) lanOptions(s *v2Stack) v2rt.LANOptions {
	return v2rt.LANOptions{
		Settings: n.lanSettings,
		Own:      n.lanOwn,
		Marked:   func() bool { return len(n.lanMarked()) > 0 },
		Sink:     n.lanSink,
		Contacts: func() []v2rt.LANContact {
			cs, err := s.ap.Contacts()
			if err != nil {
				return nil
			}
			var out []v2rt.LANContact
			for _, c := range cs {
				nb, err := hex.DecodeString(c.Node)
				if c.Blocked || err != nil || len(nb) != 32 {
					continue
				}
				ds, _ := s.rt.Devices(context.Background(), v2rt.NodeID(nb))
				for _, d := range ds {
					out = append(out, v2rt.LANContact{Device: d})
				}
			}
			return out
		},
	}
}

// OnLANNearby calls cb when a contact's device appears on or leaves this network. It returns the cancel.
func (n *NodeApi) OnLANNearby(cb func(device string, on bool)) func() {
	if n.node == nil || n.node.EventBus == nil {
		return func() {}
	}
	return n.node.EventBus.On(lanTopic, func(ev events.Event) {
		m, ok := ev.Payload.(map[string]any)
		if !ok {
			return
		}
		d, _ := m["device"].(string)
		on, _ := m["on"].(bool)
		cb(d, on)
	})
}

// lanOutside counts the live sessions to devices that are not seen on this network. A session with a friend
// nearby is not a way out; with none left the internet is gone and only the neighbours work.
func (n *NodeApi) lanOutside() int {
	st, ok := n.v2net().NetStatus()
	if !ok {
		return 0
	}
	n.lan.mu.Lock()
	near := make([]string, 0, len(n.lan.near))
	for d := range n.lan.near {
		near = append(near, d)
	}
	n.lan.mu.Unlock()
	out := 0
	for _, p := range st.Peers {
		nearby := false
		for _, d := range near {
			if p.Device != "" && strings.HasPrefix(d, p.Device) {
				nearby = true
				break
			}
		}
		if !nearby {
			out++
		}
	}
	return out
}
