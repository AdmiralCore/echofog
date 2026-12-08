package node

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/network"
	coreNode "github.com/echofog/echofog-core/pkg/node"
)

const settingsFileName = "ui_settings.json"

// SettingsDTO holds the user-changeable connection settings. Only settings that change what the node
// does are offered here; a setting takes effect the next time the node starts.
type SettingsDTO struct {
	DirectSocket   bool `json:"directSocket"`
	SocketBufferMB int  `json:"socketBufferMb"`
}

var settingsMu sync.Mutex

func settingsFromConfig(c *config.AppConfig) SettingsDTO {
	return SettingsDTO{
		DirectSocket:   c.Network.DirectSocket,
		SocketBufferMB: c.Network.SocketBufferMB,
	}
}

func applySettings(c *config.AppConfig, s SettingsDTO) {
	c.Network.DirectSocket = s.DirectSocket
	c.Network.SocketBufferMB = s.SocketBufferMB
}

func settingsPath(c *config.AppConfig) string {
	if c == nil || c.Storage.DatabasePath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(c.Storage.DatabasePath), settingsFileName)
}

// persistedSettings is the settings file: the connection settings, and the relay settings once
// the user has chosen them (until then the defaults apply).
type persistedSettings struct {
	SettingsDTO
	Relay *RelaySettingsDTO `json:"relay,omitempty"`
	// ExitFreePeers are the peers the exit serves for free when sharing the connection.
	ExitFreePeers []string `json:"exitFreePeers,omitempty"`
	// BootstrapNodes are nodes the user added to join the network through ("host:port/<peer id>"),
	// for when the built-in ones are blocked.
	BootstrapNodes []string `json:"bootstrapNodes,omitempty"`
	// VPNNoAutoSwitch: the proxy stays on the chosen exit even when it stops working.
	VPNNoAutoSwitch bool `json:"vpnNoAutoSwitch,omitempty"`
	// AccessMode is who may reach this node from its next start: "public" or "hidden" (see
	// config.AccessConfig). Empty: what the configuration says.
	AccessMode string `json:"accessMode,omitempty"`
	// V2AccessChoice is the mode chosen on the welcome screen of protocol 2, before the runtime and its store exist;
	// the first start moves it into the store.
	V2AccessChoice string `json:"v2AccessChoice,omitempty"`
	// GuardMode is how this node enters the network: "auto" (the default), "on" or "off" (see
	// config.AntiDPIConfig.GuardMode). Empty: what the configuration says.
	GuardMode string `json:"guardMode,omitempty"`
	// PinnedGuards are relays the user chose to always route through (annotated addresses). Once the
	// user has pinned any from the app, this list owns anti_dpi.pinned_guards.
	PinnedGuards []string `json:"pinnedGuards,omitempty"`
	// Proxy is the SOCKS5 proxy (Tor) the node goes out through, once the user set one from the app
	// (ProxySet; "" then means none even when the configuration names one). CallRoute is how calls
	// go: "auto", "direct" or "relay" (see config.NetworkConfig).
	// KillSwitch: whole-computer mode lets nothing out around the exit; nil: on (the default).
	KillSwitch *bool  `json:"killSwitch,omitempty"`
	ProxySet   bool   `json:"proxySet,omitempty"`
	Proxy      string `json:"proxy,omitempty"`
	CallRoute  string `json:"callRoute,omitempty"`
	// Anonymous is the anonymous mode once the user set it from the app (AnonSet): "tor", "relay"
	// or "" (off); AnonWalletDirect lets the TON wallet out while it is on (see config.NetworkConfig).
	AnonSet          bool   `json:"anonSet,omitempty"`
	Anonymous        string `json:"anonymous,omitempty"`
	AnonWalletDirect bool   `json:"anonWalletDirect,omitempty"`
	// Privacy is who may write and call; nil: the defaults.
	Privacy *coreNode.Privacy `json:"privacy,omitempty"`
	// Protocol is the node implementation the user chose for the next start: config.ProtocolV1 or
	// config.ProtocolV2; empty: no choice (see appProtocol). It is kept out of SettingsDTO so a frontend that does not know
	// the field cannot wipe it by saving the ordinary settings.
	Protocol int `json:"protocol,omitempty"`
	// LANDiscovery is the switch of nearby contacts: "auto" (empty), "on" or "off" (auto-lan.md section 8).
	LANDiscovery string `json:"lanDiscovery,omitempty"`
	// LANNetworks are the networks marked as the user's own (hashes, see lan.IfaceInfo.NetID): in auto mode
	// nearby contacts are looked for only there.
	LANNetworks []string `json:"lanNetworks,omitempty"`
	// HideAchievements is "do not show my achievements": the personal achievements are not counted
	// and are not returned (docs/protocol/v2/achievements.md §5). Local only.
	HideAchievements bool `json:"hideAchievements,omitempty"`
	// HideWrapped is "do not show me in recaps": this account's own events are left out of the recap of a group
	// (docs/protocol/v2/wrapped.md §3). Local only.
	HideWrapped bool `json:"hideWrapped,omitempty"`
}

// loadPersistedSettings applies the settings file to c. It returns what the file holds beyond the
// config (the exit's free list) and whether it held relay settings.
func loadPersistedSettings(c *config.AppConfig) (p persistedSettings, relayChosen bool) {
	p, relayChosen = loadPersistedSettingsFile(c)
	if f := int(forcedProtocol.Load()); f != 0 {
		c.Protocol = f // the launch flag: this run only, nothing is saved
	}
	return p, relayChosen
}

func loadPersistedSettingsFile(c *config.AppConfig) (p persistedSettings, relayChosen bool) {
	p.SettingsDTO = settingsFromConfig(c)
	path := settingsPath(c)
	if path == "" {
		return p, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return p, false
	}
	if json.Unmarshal(raw, &p) != nil {
		return persistedSettings{SettingsDTO: settingsFromConfig(c)}, false
	}
	applySettings(c, p.SettingsDTO)
	if p.Protocol == config.ProtocolV1 || p.Protocol == config.ProtocolV2 {
		c.Protocol = p.Protocol
	}
	if p.AccessMode == config.AccessPublic || p.AccessMode == config.AccessHidden {
		c.Access.Mode = p.AccessMode
	}
	if p.GuardMode == config.GuardAuto || p.GuardMode == config.GuardOn || p.GuardMode == config.GuardOff {
		c.AntiDPI.GuardMode = p.GuardMode
	}
	if p.ProxySet {
		if a, err := network.NormalizeProxyAddr(p.Proxy); err == nil {
			c.Network.Proxy = a
		}
	}
	if p.AnonSet {
		switch p.Anonymous {
		case "", config.AnonTor, config.AnonRelay:
			c.Network.Anonymous, c.Network.AnonWalletDirect = p.Anonymous, p.AnonWalletDirect
		default:
			c.Network.Anonymous = config.AnonRelay // a hand edit gone wrong: hide rather than show
		}
	}
	if r, err := normalizeCallRoute(p.CallRoute); err == nil && p.CallRoute != "" {
		c.Network.CallRoute = r
	}
	if pins, err := normalizePinnedGuards(p.PinnedGuards); err == nil {
		p.PinnedGuards = pins
		if len(pins) > 0 {
			c.AntiDPI.PinnedGuards = pins // the app owns the list once the user has pinned from it
		}
	} else {
		p.PinnedGuards = nil
	}
	if boot, err := normalizeBootstrap(p.BootstrapNodes); err == nil {
		p.BootstrapNodes = boot
	} else {
		p.BootstrapNodes = nil
	}
	if free, err := normalizePeerIDs(p.ExitFreePeers); err == nil {
		p.ExitFreePeers = free
	} else {
		p.ExitFreePeers = nil
	}
	if p.Relay != nil {
		r, err := normalizeRelaySettings(*p.Relay)
		if err != nil {
			return p, false // a hand-edited file with a bad entry: keep the defaults rather than half of it
		}
		applyRelaySettings(c, r)
		return p, true
	}
	return p, false
}

// saveSettingsLocked rewrites the settings file with change applied; the caller holds settingsMu.
func saveSettingsLocked(c *config.AppConfig, change func(*persistedSettings)) error {
	path := settingsPath(c)
	if path == "" {
		return errors.New("profile directory unavailable")
	}
	p := persistedSettings{SettingsDTO: settingsFromConfig(c)}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &p)
	}
	change(&p)
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

func validateSettings(s SettingsDTO) error {
	if s.SocketBufferMB < 1 || s.SocketBufferMB > 256 {
		return errors.New("socket buffer must be between 1 and 256 MB")
	}
	return nil
}

func (n *NodeApi) GetSettings() (SettingsDTO, error) {
	if n.node == nil || n.node.Cfg == nil {
		return SettingsDTO{}, errors.New("node not started")
	}
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return settingsFromConfig(n.node.Cfg), nil
}

func (n *NodeApi) SetSettings(s SettingsDTO) error {
	if n.node == nil || n.node.Cfg == nil {
		return errors.New("node not started")
	}
	if err := validateSettings(s); err != nil {
		return err
	}
	settingsMu.Lock()
	defer settingsMu.Unlock()
	if err := saveSettingsLocked(n.node.Cfg, func(p *persistedSettings) { p.SettingsDTO = s }); err != nil {
		return err
	}
	applySettings(n.node.Cfg, s)
	return nil
}

// GetProtocol is the implementation this node started with: config.ProtocolV1 or
// config.ProtocolV2. SetProtocol only saves the choice for the next start, so this value does not
// change while the node runs.
func (n *NodeApi) GetProtocol() int {
	if n.node == nil || n.node.Cfg == nil {
		return config.ProtocolV1
	}
	return n.node.Cfg.ProtocolOrDefault()
}

// SetProtocol saves the implementation for the next start. It does not restart the node and does
// not touch the running configuration: a v1 session keeps running until the app is restarted.
func (n *NodeApi) SetProtocol(protocol int) error {
	if n.node == nil || n.node.Cfg == nil {
		return errors.New("node not started")
	}
	if protocol != config.ProtocolV1 && protocol != config.ProtocolV2 {
		return errors.New("protocol must be 1 or 2")
	}
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return saveSettingsLocked(n.node.Cfg, func(p *persistedSettings) { p.Protocol = protocol })
}

// forcedProtocol is the mode the launch flag chose for this run (0: none).
var forcedProtocol atomic.Int32

// ForceProtocol makes protocol (1 or 2) the mode of this run, whatever the profile saved (the launch flag
// --protocol, T11.7). It saves nothing. Any other value, 0 included, takes the choice back.
func ForceProtocol(protocol int) {
	if protocol != config.ProtocolV1 && protocol != config.ProtocolV2 {
		protocol = 0
	}
	forcedProtocol.Store(int32(protocol))
}

// SavedProtocol is the implementation of the next start: the saved choice, or the app's default
// when nothing was saved (this run may have been forced to another by the launch flag).
func (n *NodeApi) SavedProtocol() int {
	if n.node == nil || n.node.Cfg == nil {
		return config.ProtocolV1
	}
	settingsMu.Lock()
	defer settingsMu.Unlock()
	p := savedSettings(n.node.Cfg)
	if p.Protocol != config.ProtocolV1 && p.Protocol != config.ProtocolV2 {
		return appProtocol(n.node.Cfg, p)
	}
	return p.Protocol
}
