package v2api

import (
	"sync"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/lan"
	v2rt "github.com/echofog/echofog-core/internal/v2/node"
)

// Nearby contacts (docs/protocol/v2/auto-lan.md §8): the application side, the same for the desktop and the
// phone. The host says where the settings are kept and which network the machine is on.

// TemporaryNetwork starts the identifier of a network that cannot be told apart from others after it is left:
// a mark on it is kept in memory only (auto-lan.md §8).
const TemporaryNetwork = "tmp:"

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
	// Peers lists the device ID prefixes of the live sessions.
	Peers    func() []string
	Contacts func() ([]app.Contact, error)
	Devices  func(node [32]byte) []v2rt.DeviceID
	Emit     func(device string, on bool)
}

// Nearby is the application side of the feature.
type Nearby struct {
	host LANHost
	mu   sync.Mutex
}

// NewNearby makes the application side over h.
func NewNearby(h LANHost) *Nearby { return &Nearby{host: h} }

// Settings is the switch the feature reads on every tick and datagram.
func (n *Nearby) Settings() lan.Settings { return lan.Settings{} }

// Own says whether the user marked the network with this identifier.
func (n *Nearby) Own(id string) bool { return false }

// SetNetwork marks the network the machine is on as the user's own, or takes the mark back.
func (n *Nearby) SetNetwork(own bool) error { return nil }

// SetMode saves the switch: "auto", "on" or "off".
func (n *Nearby) SetMode(mode string) error { return nil }

// Status reports the switch and what it does now.
func (n *Nearby) Status() LANStatus { return LANStatus{} }
