package v2api

import "github.com/echofog/echofog-core/pkg/api/types"

// PassView is a pass as its owner sees it (the leaf package keeps the type).
type PassView = types.PassView

// The DTOs of the network, access and contacts domains: what the protocol 2 backends answer and what the
// facade and the phone name by their old names (aliases in pkg/api/node). Plain data, no methods.

// AccessStatus is who may reach this node and the link that lets people in.
type AccessStatus struct {
	// Mode is the mode the node runs in: "public", "hidden" or "isolated".
	Mode string `json:"mode"`
	// NextMode is the mode saved for the next start, when it differs from Mode.
	NextMode string `json:"nextMode,omitempty"`
	// Link is the invitation link ("" while the node knows no address of its own yet).
	Link string `json:"link"`
	// WebLink is the same link as an https page that messengers make tappable (the EchoFog link
	// rides after "#", which never reaches the page's server).
	WebLink string `json:"webLink"`
	// LinkError says why there is no link yet.
	LinkError string `json:"linkError,omitempty"`
	// SecretFromConfig: the secret is set in the node's configuration and cannot be rotated here.
	SecretFromConfig bool         `json:"secretFromConfig"`
	Joined           []JoinedPeer `json:"joined"`
	Network          string       `json:"network"`
}

// JoinedPeer is somebody who came in with the link.
type JoinedPeer struct {
	PeerID    string `json:"peerId"`
	JoinedAt  int64  `json:"joinedAt"`
	Connected bool   `json:"connected"`
}

// ContactLinkView is the permanent contact link of the "Me" screen. Link is a bearer secret for a
// node without a listener: it is never logged.
type ContactLinkView struct {
	// Link is the short form echofog://join?v=2&k=…&p=…&h=… (objects.md §10.4), or the long one
	// echofog://join?v=2&card=…[&s=…] while there is no short one.
	Link string `json:"link"`
	// WebLink is the same link as an https page ("" when there is none).
	WebLink string `json:"webLink"`
	// ExpiresAt is the unix time the link stops opening; asking again later gives a fresh one.
	ExpiresAt int64 `json:"expiresAt"`
	// FullLink and FullWebLink are the long form beside a short Link, for a reader that cannot
	// fetch it; "" when Link is the long one.
	FullLink    string `json:"fullLink"`
	FullWebLink string `json:"fullWebLink"`
	// ShortPending says that Link is the long one because the short one is not to be had yet.
	ShortPending bool `json:"shortPending"`
}

// InviteInfo is what an invitation link says, for the app to show before connecting.
type InviteInfo struct {
	PeerID   string `json:"peerId"`
	Private  bool   `json:"private"` // the link carries an access secret (a hidden or isolated node)
	Addrs    int    `json:"addrs"`
	Relays   int    `json:"relays"`
	Protocol uint32 `json:"protocol"`
	Server   bool   `json:"server"`        // the node is a server (a relay or exit on a VPS)
	SNI      string `json:"sni,omitempty"` // the site the node's traffic looks like
}

type NetworkStats struct {
	Online         bool   `json:"online"`
	ConnectedPeers int    `json:"connectedPeers"`
	BytesRx        uint64 `json:"bytesRx"`
	BytesTx        uint64 `json:"bytesTx"`
	// State is "offline", "connecting" or "connected"; Sessions is the number of live sessions
	// and Reason the failure class behind it. No address ever goes here.
	State    string `json:"state"`
	Reason   string `json:"reason"`
	Sessions int    `json:"sessions"`
}

// GuardServer is one of the node's guards.
type GuardServer struct {
	PeerID    string `json:"peerId"`
	Addr      string `json:"addr,omitempty"`
	Connected bool   `json:"connected"`
	Pinned    bool   `json:"pinned,omitempty"` // the user pinned this relay as a way in
}

// GuardStatus is how the node enters the network and which guards it holds.
type GuardStatus struct {
	// Mode is "auto" (on for a normal app, off in the home region when allowed), "on" (always) or
	// "off" (the node dials the mesh directly, the old way).
	Mode string `json:"mode"`
	// Active: the node holds guards now (mode decided, not a server).
	Active bool `json:"active"`
	// Connected is how many guards are up; Wanted how many it aims to hold.
	Connected int           `json:"connected"`
	Wanted    int           `json:"wanted"`
	Guards    []GuardServer `json:"guards"`
	// Country is the node's own country (ISO code, "" not known yet). StoodDown: "auto" holds no
	// guards because that country does not censor (guard_auto.go).
	Country   string `json:"country,omitempty"`
	StoodDown bool   `json:"stoodDown,omitempty"`
	// Pinned are the relays the user chose to always route through (their own relay, or a trusted
	// one). Each is always held as a guard; the node leans on them first.
	Pinned []BootstrapNode `json:"pinned"`
}

// BootstrapNode is one node the app joins the network through.
type BootstrapNode struct {
	Addr      string `json:"addr"`   // host:port as given (a name stays a name)
	PeerID    string `json:"peerId"` // 64 hex
	Link      string `json:"link"`   // echofog://relay/… form, for sharing
	Connected bool   `json:"connected"`
	// Builtin marks an entry of the signed official list; Index is its 1-based number there.
	Builtin bool `json:"builtin,omitempty"`
	Index   int  `json:"index,omitempty"`
	// FromLink marks a node that came with a join link (bootstrap-list.md section 5).
	FromLink bool `json:"fromLink,omitempty"`
	// Enabled is false when the user switched a built-in entry off; a custom entry is always on.
	Enabled bool `json:"enabled"`
	// Kind is "card", "device" or "addr" for a v2 entry.
	Kind string `json:"kind,omitempty"`
}

// BootstrapStatus lists the entry nodes the user added and, if a build or the operator supplied
// any, the preset ones (BuiltIn; empty in a release: there are no built-in nodes). A link, an
// invitation or a node address from a friend gets the app into the network.
type BootstrapStatus struct {
	BuiltIn []BootstrapNode `json:"builtIn"`
	Custom  []BootstrapNode `json:"custom"`
	Peers   int             `json:"peers"` // peers connected right now
	// Protocol is 1 or 2: the v2 screen can toggle the built-in entries and check a node.
	Protocol int `json:"protocol,omitempty"`
	// Seq and Expires are the signed official list's sequence and term (Unix seconds), v2 only.
	Seq     uint64 `json:"seq,omitempty"`
	Expires int64  `json:"expires,omitempty"`
	// Source is where the signed list comes from and how the last update went, v2 only. Nil when
	// the build and the profile have no release keys: the manager is off, as in an OSS build.
	Source *ReleaseSource `json:"source,omitempty"`
	// Remembered are the nodes kept for the days the entry nodes are silent; ViaRemembered says that the
	// connection stands on one of them now.
	Remembered    []RememberedNode `json:"remembered,omitempty"`
	ViaRemembered bool             `json:"viaRemembered,omitempty"`
}

// RememberedNode is one remembered node as the screen shows it: no address.
type RememberedNode struct {
	ID     string `json:"id"`
	Role   string `json:"role"`   // entry, relay or mailbox
	LastOK int64  `json:"lastOk"` // Unix seconds
}

// ReleaseSource is the state of the entry-list update source (SURV-4) for the settings screen: the
// number of configured mirrors, which one last delivered, when the list was applied, and the class
// of the last failure. It never names an address of a mirror in Error.
type ReleaseSource struct {
	Mirrors int    `json:"mirrors"`
	Mirror  int    `json:"mirror"`
	Host    string `json:"host,omitempty"`
	// At is when the mirror last delivered the manifest (Unix seconds).
	At int64 `json:"at,omitempty"`
	// Updated is released_at of the applied manifest, i.e. when the list was updated (Unix seconds).
	Updated int64 `json:"updated,omitempty"`
	// Version is the release version of the applied manifest.
	Version string `json:"version,omitempty"`
	// Error is the class of the last failed update: malformed, signature, expired, stale,
	// too-large, source or network. Empty after a success.
	Error string `json:"error,omitempty"`
}

// ConnectionReport is the report as text, and the fields an issue form takes on its own.
type ConnectionReport struct {
	Text     string `json:"text"`     // for publication: names nobody and no place
	Full     string `json:"full"`     // with the IDs and addresses the log has: not for publication
	Country  string `json:"country"`  // ISO code, "" not known
	Provider string `json:"provider"` // the ISP, "" not known
	Version  string `json:"version"`
}

// PassRequest makes or extends a pass. On a new pass Days 0 means it never ends, Devices 0 means
// two and GB 0 means no traffic limit; when extending, the Days and GB are added and Devices and
// Label change only when set.
type PassRequest struct {
	Label      string  `json:"label,omitempty"`
	Days       float64 `json:"days,omitempty"`
	Devices    int     `json:"devices,omitempty"`
	GB         float64 `json:"gb,omitempty"`
	ResetUsage bool    `json:"resetUsage,omitempty"` // extending: count the traffic from zero again
}

// UpdateNotice is a release the UI offers (T11.5). Nothing is downloaded or installed.
type UpdateNotice struct {
	Version    string   `json:"version"`
	NotesURL   string   `json:"notesUrl,omitempty"`
	Important  bool     `json:"important"`
	Components []string `json:"components,omitempty"`
}

// ErrorScreenInfo is a full-screen error the UI shows for a code.
type ErrorScreenInfo struct {
	Code  string `json:"code"`
	Title string `json:"title"`
	Text  string `json:"text"`
}

// ProxyStatus is the proxy and call route saved for the next start and those in effect now.
type ProxyStatus struct {
	Proxy     string `json:"proxy"`     // SOCKS5 host:port saved for the next start, "" none
	CallRoute string `json:"callRoute"` // "auto", "direct" or "relay", saved for the next start
	// Running is the proxy the node goes through now ("" none); RunningCallRoute how calls go now
	// (with a proxy on, "auto" is "relay").
	Running          string `json:"running"`
	RunningCallRoute string `json:"runningCallRoute"`
	Restart          bool   `json:"restart"` // what is saved differs from what runs: restart the app
}

// AnonymityStatus is the anonymous mode saved for the next start and the one in effect now.
type AnonymityStatus struct {
	Mode         string `json:"mode"`         // saved for the next start: "tor", "relay" or ""
	WalletDirect bool   `json:"walletDirect"` // saved: the TON wallet may reach its servers directly
	Running      string `json:"running"`      // in effect now
	// SeenBy is who sees this computer's address now: "nobody" (Tor), "relay" (the own relay
	// alone), or "network" (the nodes this one links to, as without anonymous mode).
	SeenBy string `json:"seenBy"`
	// Broken says why the mode in effect cannot hold ("" when it does): the node then connects
	// nowhere.
	Broken  string   `json:"broken,omitempty"`
	Proxy   string   `json:"proxy,omitempty"`   // the Tor proxy in effect
	Relays  []string `json:"relays,omitempty"`  // the relays the node may connect to now (relay mode)
	Restart bool     `json:"restart,omitempty"` // what is saved differs from what runs
	// HasProxy and HasRelay: what the saved settings give each mode to work with.
	HasProxy bool `json:"hasProxy"`
	HasRelay bool `json:"hasRelay"`
	// RelayAvailable and RelayNote: protocol 2 shows the own-relay mode but cannot run it yet (T11.6b);
	// RelayNote is the caption under it ("" when the mode works).
	RelayAvailable bool   `json:"relayAvailable"`
	RelayNote      string `json:"relayNote,omitempty"`
}

// RelaySettingsDTO is what the user chooses about relaying. The server part is what this node does
// for others; Relays is which relays this node itself prefers.
type RelaySettingsDTO struct {
	Server        bool     `json:"server"`        // relay calls and messages for others
	Private       bool     `json:"private"`       // serve only AllowedPeers, do not advertise
	SignalingOnly bool     `json:"signalingOnly"` // only help peers connect directly; relay no traffic
	AllowedPeers  []string `json:"allowedPeers"`  // peer IDs a private relay serves
	Relays        []string `json:"relays"`        // "host:port/<peer id>" (or ws URL) to connect to and prefer
	// ListenPort fixes the port this node listens on, so its relay link stays the same after a
	// restart; 0 picks a free port at every start. Takes effect after a restart.
	ListenPort int `json:"listenPort"`
}

// DeviceStateDTO is the role of this device in the account's device list (MULTIDEVICE-1). A device that only
// reads shows Banner and the button "make this device the main one".
type DeviceStateDTO struct {
	Devices  int    `json:"devices"`
	Primary  bool   `json:"primary"`
	ReadOnly bool   `json:"readOnly"`
	Banner   string `json:"banner,omitempty"`
	// Revoked: this device was removed from the account; Erase: its profile is a linked copy and is to be erased.
	Revoked bool `json:"revoked,omitempty"`
	Erase   bool `json:"erase,omitempty"`
	// CanTakeOver: the old primary device is gone and this one may take the account over.
	CanTakeOver bool `json:"canTakeOver,omitempty"`
}

// DeviceDTO is a device of the account in the list of devices.
type DeviceDTO struct {
	ID      string `json:"id,omitempty"`
	Label   string `json:"label,omitempty"`
	Primary bool   `json:"primary"`
	This    bool   `json:"this"`
	Added   int64  `json:"added"`
}

// RelayStatus is the relay settings together with what they produce right now.
type RelayStatus struct {
	Settings RelaySettingsDTO `json:"settings"`
	// Chosen: the user saved relay settings. False means the defaults are in effect, which make
	// every desktop a public relay.
	Chosen bool `json:"chosen"`
	// Link is the relay link to give to others, empty when they could not reach this node.
	Link string `json:"link"`
	// WebLink is the relay link as an https page that messengers make tappable.
	WebLink string `json:"webLink"`
	Addr    string `json:"addr"`
	NAT     string `json:"nat"`
	Mapped  bool   `json:"mapped"`
	Reason  string `json:"reason"` // why there is no link (English; the UI uses Code)
	Code    string `json:"code"`   // reason code the UI translates: connecting|nomap|cgnat|symmetric
	// RestartNeeded: the listen port was changed and is not in use yet.
	RestartNeeded bool `json:"restartNeeded"`

	ActiveCircuits int    `json:"activeCircuits"`
	BytesRouted    uint64 `json:"bytesRouted"`
	Forwarded      uint64 `json:"forwarded"`
	AccessRefused  uint64 `json:"accessRefused"`

	Using []RelayUse `json:"using"`
}

// RelayUse is one relay from Settings.Relays and whether this node is connected to it.
type RelayUse struct {
	Addr      string `json:"addr"`
	PeerID    string `json:"peerId"`
	Connected bool   `json:"connected"`
}

// PeerStateDTO says that the connection to a peer came up or went away.
type PeerStateDTO struct {
	PeerID string `json:"peer_id"`
	Online bool   `json:"online"`
}

// NetClassStatus is the "network class" setting of protocol 2 (SURV-8b).
type NetClassStatus struct {
	Protocol int `json:"protocol"`
	// Choice is the saved setting: "" automatic, "wired" or "mobile".
	Choice string `json:"choice,omitempty"`
	// Effective and Source come from the running node: the class in force and where it comes from
	// (user, platform or none).
	Effective string `json:"effective,omitempty"`
	Source    string `json:"source,omitempty"`
}
