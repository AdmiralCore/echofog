package v2api

import (
	"context"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/lan"
	v2rt "github.com/echofog/echofog-core/internal/v2/node"
)

// Nearby contacts (docs/protocol/v2/auto-lan.md §8): the application side, the same for the desktop and the
// phone. The host says where the settings are kept and which network the machine is on. The choice is saved at
// once and read by the running feature on its next tick; an anonymous mode that is saved or running is a hard
// off that no choice overrides.

// TemporaryNetwork starts the identifier of a network that cannot be told apart from others after it is left:
// a mark on it is kept in memory only (auto-lan.md §8).
const TemporaryNetwork = "tmp:"

// maxLANNetworks bounds the marked networks kept; the oldest mark goes first.
const maxLANNetworks = 32

// What the user is told when a choice cannot be taken.
var (
	ErrLANNetwork = errors.New("Эту сеть не удаётся отличить от других, поэтому отметить её нельзя")
	ErrLANMode    = errors.New("Режим поиска друзей: auto, on или off")
)

// LANStatus is the setting and what it does now. No address, port or key is in it.
type LANStatus struct {
	// Mode is the saved choice: "auto" (the default), "on" or "off".
	Mode string `json:"mode"`
	// State is "on", "off", "locked" or "unavailable".
	State string `json:"state"`
	// Locked says why the switch is a hard off: "anonymous", "strict" or "relay". "" when it is not.
	Locked string `json:"locked,omitempty"`
	// Nearby lists the contacts (hex node IDs) whose device answered on this network now.
	Nearby []string `json:"nearby"`
	// OverLAN lists the contacts with a live session that goes over this network now. Seen nearby is not enough.
	OverLAN []string `json:"overLan"`
	// Network is "own", "other", or "" when the network cannot be marked.
	Network string `json:"network,omitempty"`
	// Outside counts the live sessions to devices that are not on this network.
	Outside int `json:"outside"`
	// Temporary says that a mark on this network lasts only until it is left.
	Temporary bool `json:"temporary,omitempty"`
}

// LANSaved is what is kept between runs.
type LANSaved struct {
	Mode             string
	Networks         []string
	Anonymous, Proxy bool
}

// LANHost is what the application side needs of its host. Any function may be nil.
type LANHost struct {
	Saved func() LANSaved
	// Save changes the saved choice and marks.
	Save func(func(mode *string, networks *[]string)) error
	// Anonymous, Strict and RelayOnly are the running modes that lock the switch.
	Anonymous, Strict, RelayOnly func() bool
	// Here lists the identifiers of the networks the machine is on.
	Here func() []string
	// State is the state of the running feature; false when none runs.
	State func() (string, bool)
	Poke  func()
	// Peers lists the device ID prefixes of the live sessions; false when they cannot be told.
	Peers func() ([]string, bool)
	// Sessions are the live sessions with the path each one sends on.
	Sessions func() []v2rt.SessionStatus
	Contacts func() ([]app.Contact, error)
	// Heard names the contacts that have said something to this account; only they are looked for. nil: none.
	Heard   func() map[string]bool
	Devices func(ctx context.Context, node v2rt.NodeID) []v2rt.DeviceID
	Emit    func(device string, on bool)
}

// Nearby is the application side of the feature.
type Nearby struct {
	host LANHost

	mu     sync.Mutex
	near   map[string]bool // hex device IDs seen nearby now
	temp   map[string]bool // marks of networks that cannot be remembered
	own    map[string]bool // the saved marks, read with cached
	cached lan.Settings
	at     time.Time
}

// NewNearby makes the application side over h.
func NewNearby(h LANHost) *Nearby {
	return &Nearby{host: h, near: map[string]bool{}, temp: map[string]bool{}, own: map[string]bool{}}
}

func lanAsked(f func() bool) bool { return f != nil && f() }

func lanModeValid(m string) bool { return m == "auto" || m == "on" || m == "off" }

func (n *Nearby) saved() LANSaved {
	var s LANSaved
	if n.host.Saved != nil {
		s = n.host.Saved()
	}
	if !lanModeValid(s.Mode) {
		s.Mode = "auto"
	}
	return s
}

func (n *Nearby) here() []string {
	if n.host.Here == nil {
		return nil
	}
	return n.host.Here()
}

// Settings is the switch the feature reads on every tick and datagram.
func (n *Nearby) Settings() lan.Settings {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.at.IsZero() && time.Since(n.at) < 2*time.Second {
		return n.cached
	}
	s := n.saved()
	n.own = map[string]bool{}
	for _, id := range s.Networks {
		n.own[id] = true
	}
	strict := lanAsked(n.host.Strict)
	n.cached = lan.Settings{Mode: lan.ParseMode(s.Mode, true), Anonymous: s.Anonymous || lanAsked(n.host.Anonymous), Proxy: s.Proxy,
		Strict: strict || lanAsked(n.host.RelayOnly), FullTunnel: strict}
	n.at = time.Now()
	return n.cached
}

// Invalidate makes the next read go to the saved settings and the running modes.
func (n *Nearby) Invalidate() {
	n.mu.Lock()
	n.at = time.Time{}
	n.mu.Unlock()
}

// Refresh is Invalidate and a tick of the running feature now.
func (n *Nearby) Refresh() {
	n.Invalidate()
	if n.host.Poke != nil {
		n.host.Poke()
	}
}

// Own says whether the user marked the network with this identifier.
func (n *Nearby) Own(id string) bool {
	n.Settings() // reads the marks anew when they are stale
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.own[id] || n.temp[id]
}

// Marked says whether the user has marked any network at all.
func (n *Nearby) Marked() bool {
	n.mu.Lock()
	temp := len(n.temp) > 0
	n.mu.Unlock()
	return temp || len(n.saved().Networks) > 0
}

// SetNetwork marks the network the machine is on as the user's own, or takes the mark back.
func (n *Nearby) SetNetwork(own bool) error {
	here := n.here()
	if len(here) == 0 {
		return ErrLANNetwork
	}
	var lasting []string
	n.mu.Lock()
	for _, id := range here {
		switch {
		case !strings.HasPrefix(id, TemporaryNetwork):
			lasting = append(lasting, id)
		case own:
			n.temp[id] = true
		default:
			delete(n.temp, id)
		}
	}
	n.mu.Unlock()
	if len(lasting) > 0 && n.host.Save != nil {
		err := n.host.Save(func(_ *string, marks *[]string) {
			*marks = slices.DeleteFunc(*marks, func(id string) bool { return slices.Contains(lasting, id) })
			if own {
				*marks = append(*marks, lasting...)
				if over := len(*marks) - maxLANNetworks; over > 0 {
					*marks = (*marks)[over:]
				}
			}
		})
		if err != nil {
			return err
		}
	}
	n.Refresh()
	return nil
}

// SetMode saves the switch: "auto", "on" or "off".
func (n *Nearby) SetMode(mode string) error {
	mode = strings.TrimSpace(mode)
	if !lanModeValid(mode) {
		return ErrLANMode
	}
	if n.host.Save != nil {
		if err := n.host.Save(func(m *string, _ *[]string) { *m = mode }); err != nil {
			return err
		}
	}
	n.Refresh()
	return nil
}

// Status reports the switch and what it does now.
func (n *Nearby) Status() LANStatus {
	s := n.saved()
	st := LANStatus{Mode: s.Mode, State: "off", Nearby: []string{}, OverLAN: []string{}}
	if n.host.State != nil {
		if state, ok := n.host.State(); ok {
			st.State = state
			st.Nearby = n.contactsOf(n.seen())
			if n.host.Sessions != nil {
				st.OverLAN = n.contactsOf(lanSessionDevices(n.host.Sessions()))
			}
		}
	}
	st.Outside = n.outside()
	for _, id := range n.here() {
		st.Temporary = strings.HasPrefix(id, TemporaryNetwork)
		if n.Own(id) {
			st.Network = "own"
			break
		}
		st.Network = "other"
	}
	switch {
	case s.Anonymous || lanAsked(n.host.Anonymous):
		st.State, st.Locked = "locked", "anonymous"
	case lanAsked(n.host.Strict):
		st.State, st.Locked = "locked", "strict"
	case lanAsked(n.host.RelayOnly):
		st.State, st.Locked = "locked", "relay"
	}
	if st.Locked != "" {
		st.Nearby, st.OverLAN = []string{}, []string{}
	}
	return st
}

// Sink keeps the set of devices nearby and tells the host.
func (n *Nearby) Sink(ev lan.PublicEvent) {
	n.mu.Lock()
	if ev.On {
		n.near[ev.Device] = true
	} else {
		delete(n.near, ev.Device)
	}
	n.mu.Unlock()
	if n.host.Emit != nil {
		n.host.Emit(ev.Device, ev.On)
	}
}

func (n *Nearby) seen() map[string]bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return maps.Clone(n.near)
}

// devicesOf are the contacts with their devices.
func (n *Nearby) devicesOf(each func(c app.Contact, ds []v2rt.DeviceID)) {
	if n.host.Contacts == nil || n.host.Devices == nil {
		return
	}
	cs, err := n.host.Contacts()
	if err != nil {
		return
	}
	for _, c := range cs {
		nb, err := hex.DecodeString(c.Node)
		if err != nil || len(nb) != 32 {
			continue
		}
		each(c, n.host.Devices(context.Background(), v2rt.NodeID(nb)))
	}
}

// contactsOf maps devices (hex) to the contacts they belong to.
func (n *Nearby) contactsOf(devices map[string]bool) []string {
	out := []string{}
	if len(devices) == 0 {
		return out
	}
	n.devicesOf(func(c app.Contact, ds []v2rt.DeviceID) {
		for _, d := range ds {
			if devices[hex.EncodeToString(d[:])] {
				out = append(out, c.Node)
				return
			}
		}
	})
	sort.Strings(out)
	return out
}

// lanSessionDevices lists the devices (hex) whose session sends over a marked network now.
func lanSessionDevices(sessions []v2rt.SessionStatus) map[string]bool {
	out := map[string]bool{}
	for _, s := range sessions {
		if s.Via == v2rt.ViaLAN {
			out[hex.EncodeToString(s.Device[:])] = true
		}
	}
	return out
}

// outside counts the live sessions to devices that are not seen on this network. A session with a friend nearby
// is not a way out; with none left the internet is gone and only the neighbours work.
func (n *Nearby) outside() int {
	if n.host.Peers == nil {
		return 0
	}
	peers, ok := n.host.Peers()
	if !ok {
		return 0
	}
	near, out := slices.Collect(maps.Keys(n.seen())), 0
	for _, p := range peers {
		if p == "" || !slices.ContainsFunc(near, func(d string) bool { return strings.HasPrefix(d, p) }) {
			out++
		}
	}
	return out
}

// Contacts are the devices the feature looks for: those of the mutual contacts (auto-lan.md §2). A contact
// added from this side alone has said nothing, and is not told that this device is on its network.
func (n *Nearby) Contacts() []v2rt.LANContact {
	var out []v2rt.LANContact
	var heard map[string]bool
	if n.host.Heard != nil {
		heard = n.host.Heard()
	}
	n.devicesOf(func(c app.Contact, ds []v2rt.DeviceID) {
		if c.Blocked || !heard[c.Node] {
			return
		}
		for _, d := range ds {
			out = append(out, v2rt.LANContact{Device: d})
		}
	})
	return out
}

// Options are what the host gives the runtime to start the feature; the transport is the host's to add.
func (n *Nearby) Options() v2rt.LANOptions {
	return v2rt.LANOptions{Settings: n.Settings, Own: n.Own, Marked: n.Marked, Sink: n.Sink, Contacts: n.Contacts}
}
