package node

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"sync/atomic"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/lan"
	v2rt "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"github.com/echofog/echofog-core/pkg/events"
)

// Nearby contacts (docs/protocol/v2/auto-lan.md §8): the switch "find friends on this network". The rules are
// in v2api.Nearby, shared with the phone; here are the settings file and the running modes of the computer.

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
	// Temporary says that a mark on this network lasts only until it is left.
	Temporary bool `json:"temporary,omitempty"`
}

const lanTopic = "lan:nearby"

// lanState is what the facade keeps of the feature across a restart of the runtime.
type lanState struct {
	once sync.Once
	side *v2api.Nearby
	// here lists the networks of this computer in place of the running feature (tests).
	here func() []string
	// net and vpn are the v2 backends the feature reads from its own goroutine; the facade's backends field is
	// written by AttachV2 and AttachV2VPN without a lock, so they are published here.
	net atomic.Pointer[v2NetBackend]
	vpn atomic.Pointer[v2VPNBackend]
	// stack is the stack the feature runs over. What the feature's goroutine asks must not take v2l: a stop holds
	// it while it waits for that goroutine.
	stack atomic.Pointer[v2Stack]
}

// nearby is the application side of the feature, made once.
func (n *NodeApi) nearby() *v2api.Nearby {
	n.lan.once.Do(func() {
		n.lan.side = v2api.NewNearby(v2api.LANHost{
			Saved: n.lanSaved, Save: n.lanSave,
			Anonymous: n.torRunning, Strict: n.wholeRunning, RelayOnly: n.relayOnly,
			Here: n.lanHere,
			State: func() (string, bool) {
				if s := n.currentV2(); s != nil && s.lan != nil {
					return s.lan.State().State, true
				}
				return "", false
			},
			Poke: func() {
				if s := n.currentV2(); s != nil && s.lan != nil {
					s.lan.Poke()
				}
			},
			Peers: func() (out []string, ok bool) {
				st, ok := n.v2net().NetStatus()
				for _, p := range st.Peers {
					out = append(out, p.Device)
				}
				return out, ok
			},
			Sessions: func() []v2rt.SessionStatus {
				if s := n.lan.stack.Load(); s != nil && s.rt != nil {
					return s.rt.Status().Sessions
				}
				return nil
			},
			Contacts: func() ([]app.Contact, error) {
				if s := n.lan.stack.Load(); s != nil && s.ap != nil {
					return s.ap.Contacts()
				}
				return nil, nil
			},
			Heard: func() map[string]bool {
				if s := n.lan.stack.Load(); s != nil && s.ap != nil {
					return s.ap.Heard()
				}
				return nil
			},
			Devices: func(ctx context.Context, id v2rt.NodeID) []v2rt.DeviceID {
				s := n.lan.stack.Load()
				if s == nil || s.rt == nil {
					return nil
				}
				ds, _ := s.rt.Devices(ctx, id)
				return ds
			},
			Emit: func(device string, on bool) {
				if n.node != nil && n.node.EventBus != nil {
					n.node.EventBus.Emit(lanTopic, map[string]any{"device": device, "on": on})
				}
			},
		})
	})
	return n.lan.side
}

// lanSaved reads the saved choice, the marks and the privacy settings that lock the switch.
func (n *NodeApi) lanSaved() v2api.LANSaved {
	out := v2api.LANSaved{Mode: "auto"}
	if n.node == nil || n.node.Cfg == nil {
		return out
	}
	cfg := n.node.Cfg
	out.Anonymous, out.Proxy = cfg.Network.Anonymous != "", cfg.Network.Proxy != ""
	settingsMu.Lock()
	raw, err := os.ReadFile(settingsPath(cfg))
	settingsMu.Unlock()
	var p persistedSettings
	if err != nil || json.Unmarshal(raw, &p) != nil {
		return out
	}
	out.Mode, out.Networks = p.LANDiscovery, p.LANNetworks
	if p.AnonSet {
		out.Anonymous = p.Anonymous != ""
	}
	if p.ProxySet {
		out.Proxy = p.Proxy != ""
	}
	return out
}

func (n *NodeApi) lanSave(change func(mode *string, networks *[]string)) error {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return saveSettingsLocked(n.node.Cfg, func(p *persistedSettings) { change(&p.LANDiscovery, &p.LANNetworks) })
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
	s := n.lan.stack.Load()
	return s != nil && s.rt != nil && s.rt.RelayOnlyChosen()
}

// lanSettings is the switch the feature reads on every tick and datagram.
func (n *NodeApi) lanSettings() lan.Settings { return n.nearby().Settings() }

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

func (n *NodeApi) currentV2() *v2Stack {
	n.v2l.Lock()
	defer n.v2l.Unlock()
	return n.v2s
}

// SetLANNetwork marks the network this computer is on as the user's own, or takes the mark back. It applies at once.
func (n *NodeApi) SetLANNetwork(own bool) error {
	if n.node == nil || n.node.Cfg == nil || !n.node.Cfg.IsV2() {
		return &v2UserError{Msg: "Поиск друзей в локальной сети есть только в протоколе 2"}
	}
	return lanUserError(n.nearby().SetNetwork(own))
}

// SetLANDiscovery saves the switch ("auto", "on" or "off"). It applies at once.
func (n *NodeApi) SetLANDiscovery(mode string) error {
	if n.node == nil || n.node.Cfg == nil || !n.node.Cfg.IsV2() {
		return &v2UserError{Msg: "Поиск друзей в локальной сети есть только в протоколе 2"}
	}
	return lanUserError(n.nearby().SetMode(mode))
}

func lanUserError(err error) error {
	if errors.Is(err, v2api.ErrLANMode) || errors.Is(err, v2api.ErrLANNetwork) {
		return &v2UserError{Msg: err.Error()}
	}
	return err
}

// GetLANDiscovery reports the switch of nearby contacts.
func (n *NodeApi) GetLANDiscovery() (LANStatus, error) {
	if n.node == nil || n.node.Cfg == nil || !n.node.Cfg.IsV2() {
		return LANStatus{Mode: "auto", State: "unavailable", Nearby: []string{}, OverLAN: []string{}}, nil
	}
	return LANStatus(n.nearby().Status()), nil
}

// startLAN starts the feature over the running stack. A failure leaves it off: the messenger works without it.
func (n *NodeApi) startLAN(s *v2Stack) {
	if s.rt == nil || s.ap == nil {
		return
	}
	n.lan.stack.Store(s)
	l, err := s.rt.StartLAN(n.nearby().Options())
	if err != nil {
		if n.Logger != nil {
			n.Logger.Warn("nearby contacts are off", "err", err)
		}
		return
	}
	s.lan = l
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
