package node

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/network"
	"github.com/echofog/echofog-core/internal/services/filexfer"
	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/noise3"
	"github.com/echofog/echofog-core/internal/v2/chat"
	"github.com/echofog/echofog-core/internal/v2/clock"
	"github.com/echofog/echofog-core/internal/v2/entrymem"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/releasekeys"
	"github.com/echofog/echofog-core/internal/v2/shape"
	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/api/v2api"
)

// v2Hooks replace the network edges of the v2 stack. Production leaves them nil; tests put two
// stacks of one process on in-memory carriers.
type v2Hooks struct {
	// Listen returns the carrier listeners the runtime accepts on and the listeners its cards
	// advertise. Nil: the node's own settings decide (v2Settings).
	Listen func(dev *identity.Device) ([]carrier.Listener, []cards.Listener)
	// Dialer wraps the runtime for the link service. Nil: the runtime dials.
	Dialer func(rt *node.Runtime) links.Dialer
	// AccessListener builds the listener of an invitation slot. Nil: the node's own.
	AccessListener node.AccessListenerFactory
	// Roles are the roles of the runtime (a desktop has none); tests give two stacks the DHT server
	// role so they find each other's records without a network.
	Roles []node.Role
	// ChatDir replaces the DHT as the place accounts are looked up (two stacks of one process).
	ChatDir chat.Directory
	// ReleaseKeys are the release public keys of the build (tests). Nil leaves the release
	// manager off, as in a build without release keys.
	ReleaseKeys []keys.AKey
	// ListKeys, ListSites and ListHTTP replace the list keys of the build, the sites of the signed
	// entry list and the client that asks them (tests).
	ListKeys  []keys.AKey
	ListSites []string
	ListHTTP  func() *http.Client
	// HTTP replaces the node's own lookup client (tests of the release mirrors). Nil uses
	// NodeApi.OwnHTTPClient, through the proxy or the VPN exit, or no client in anonymous mode.
	HTTP func() *http.Client
	// OnConfig sees the configuration the runtime is made from (tests).
	OnConfig func(*node.Config)
}

// v2Settings is <profile>/v2/node.json: where this desktop listens, which address it advertises and
// the bootstrap list. All of it is optional: a desktop without a listener is a client behind its
// NAT and is reached through the network (DHT, relays, hole punching).
type v2Settings struct {
	// Listen is the UDP address to bind ("0.0.0.0:4430"); Advertise the host written into the cards.
	Listen    string `json:"listen,omitempty"`
	Advertise string `json:"advertise,omitempty"`
	// Bootstrap is the path of a bootstrap list (T5.5) or the user's entries (T5.6), or both.
	Bootstrap bootstrapSetting `json:"bootstrap,omitempty"`
	// Country is the user's country choice (V2-FIELD-1): "" automatic, "none" do not specify,
	// otherwise a two-letter code. It outranks GeoIP in the route policy.
	Country string `json:"country,omitempty"`
	// JoinPage is the join page the https form of a space invitation points at (host and path, no
	// scheme); "" is the build's page. A text that names no page is ignored.
	JoinPage string `json:"join_page,omitempty"`
	// Release is the source of the entry-list update (SURV-4): the release keys this profile
	// trusts and the https mirrors of the release page. Empty keys fall back to the build's;
	// empty mirrors leave the mirror source off. Neither is ever compiled into the source tree.
	Release *releaseSetting `json:"release,omitempty"`
	// NetClass is the user's network class (SURV-8b): "" automatic (the platform report, else wired),
	// "wired" or "mobile". It outranks the platform report.
	NetClass string `json:"net_class,omitempty"`
	// Volunteer is the voluntary mail server (K10); nil: never turned on.
	Volunteer *volunteerSetting `json:"volunteer,omitempty"`
	// Mailbox is what a server that holds mail takes, in all and from one node in a day; a zero field
	// keeps the anchor's default.
	Mailbox struct {
		TotalItems       int   `json:"total_items,omitempty"`
		TotalBytes       int64 `json:"total_bytes,omitempty"`
		QuotaItemsPerDay int   `json:"quota_items_per_day,omitempty"`
		QuotaBytesPerDay int64 `json:"quota_bytes_per_day,omitempty"`
	} `json:"mailbox,omitzero"`
	// Relay is how many circuits a server that relays carries, for one session and in all; a zero field
	// keeps the anchor's default.
	Relay struct {
		PerSession int `json:"per_session,omitempty"`
		Total      int `json:"total,omitempty"`
	} `json:"relay,omitzero"`
}

// releaseSetting is node.json "release": the release public keys the profile trusts (Ed25519, hex,
// base64 or the akey text form) and the https mirrors of the release page in the order to try.
type releaseSetting struct {
	Keys    []string `json:"keys,omitempty"`
	Mirrors []string `json:"mirrors,omitempty"`
	// RulesKey is the curator's public key (hex, 32 bytes) that signed route rules must verify under
	// (SURV-8b). It is separate from Keys; empty means the build's key, and none means no rules are taken.
	RulesKey string `json:"rules_key,omitempty"`
}

// bootstrapSetting is node.json "bootstrap": a file path (the T5.5 list), the user's own entries
// (T5.6), or an object {"path": …, "entries": […]} when both are used.
type bootstrapSetting struct {
	Path    string
	Entries []string
}

func (b *bootstrapSetting) UnmarshalJSON(raw []byte) error {
	var path string
	if err := json.Unmarshal(raw, &path); err == nil {
		b.Path, b.Entries = path, nil
		return nil
	}
	var entries []string
	if err := json.Unmarshal(raw, &entries); err == nil {
		b.Path, b.Entries = "", entries
		return nil
	}
	var both struct {
		Path    string   `json:"path"`
		Entries []string `json:"entries"`
	}
	if err := json.Unmarshal(raw, &both); err != nil {
		return err
	}
	b.Path, b.Entries = both.Path, both.Entries
	return nil
}

func (b bootstrapSetting) MarshalJSON() ([]byte, error) {
	if b.Path != "" && len(b.Entries) > 0 {
		return json.Marshal(struct {
			Path    string   `json:"path"`
			Entries []string `json:"entries"`
		}{b.Path, b.Entries})
	}
	if b.Path != "" {
		return json.Marshal(b.Path)
	}
	return json.Marshal(b.Entries)
}

// clockProxy is the route of the clock's CDN check: the same SOCKS5 proxy or VPN exit the
// app's own lookups use (T11.6a). allowed is false in anonymous mode with no route out: the
// check stays off rather than show the address.
func (n *NodeApi) clockProxy() (proxy *url.URL, allowed bool) {
	p := network.OutboundProxy()
	if p == "" && n.node != nil && n.node.Cfg != nil && n.node.Cfg.IsV2() {
		p = n.node.Cfg.Network.Proxy
	}
	if p != "" {
		return &url.URL{Scheme: "socks5", Host: p}, true
	}
	n.vpn.mu.Lock()
	srv := n.vpn.server
	n.vpn.mu.Unlock()
	if srv != nil {
		if a := srv.Addr(); a != nil {
			return &url.URL{Scheme: "socks5", Host: a.String()}, true
		}
	}
	if n.node != nil && n.node.AnonMode() != "" {
		return nil, false
	}
	return nil, true
}

const (
	v2SettingsFile  = "node.json"
	v2DeviceNS      = "v2/desktop"
	v2DeviceKey     = "device"
	v2DeviceListSeq = "devlist-seq"
	v2AppNS         = "v2/app"
	v2Version       = "0.3.0"
	maxV2Settings   = 64 << 10
	// maxReleaseMirrors caps the mirrors of the release page a profile may list (SURV-4).
	maxReleaseMirrors = 8
)

// v2Stack is the running protocol 2 runtime of this facade.
type v2Stack struct {
	st      *store.Store
	account *identity.Account
	device  *identity.Device
	ids     *store.IDs
	rt      *node.Runtime
	ap      *app.App
	calls   *app.Calls
	lan     *node.LAN // nearby contacts (auto-lan.md); nil when it did not start
	mode    app.Mode
	// dir is the profile's v2 directory (node.json, the bootstrap update file).
	dir string
	// mem is the memory of reached nodes, opened once (v2_entry_host.go).
	memOnce sync.Once
	mem     *entrymem.Memory
	// names is the user-name client of this session (v2_names.go).
	names *v2Names
	// boot is the official entry list and the user's entries (T5.6).
	boot *bootstrap.Manager
	// keep redials the runtime while no live sessions remain and watches the interfaces.
	keep *v2Keeper
	// bootMu serialises the delivery of the list from a manifest (T5.6).
	bootMu sync.Mutex
	log    *slog.Logger

	ctx      context.Context
	cancel   context.CancelFunc // stops the goroutines of the stack (the bootstrap, the publication)
	wg       sync.WaitGroup
	ingested atomic.Int32
}

var (
	errV2NotV2    = errors.New("v2 runtime: the profile runs protocol 1")
	errV2NoListen = errors.New("v2 runtime: hidden mode needs a listen address in the v2 settings")
)

// startV2 builds and starts the v2 runtime and attaches it to the facade (protocol 2 only).
func (n *NodeApi) startV2() error {
	n.v2l.Lock()
	defer n.v2l.Unlock()
	return n.startV2Locked()
}

func (n *NodeApi) startV2Locked() error {
	if n.node == nil || n.node.Cfg == nil || !n.node.Cfg.IsV2() {
		return errV2NotV2
	}
	if n.v2s != nil {
		return nil
	}
	// a proxy, Tor, anonymous mode or an own relay that protocol 2 cannot take: no network at all
	if usesOwnRoute(n.node.Cfg, savedSettings(n.node.Cfg)) {
		n.blockV2()
		return nil
	}
	n.unblockV2()
	s, err := n.buildV2()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(n.node.Ctx)
	s.ctx, s.cancel = ctx, cancel
	// "who can write to me", as the window saves it, read for every message of a stranger
	s.ap.SetMessagePolicy(func() string { return n.node.GetPrivacy().Messages })
	if err := s.ap.Start(ctx); err != nil {
		cancel()
		s.close()
		return fmt.Errorf("v2 runtime: %w", err)
	}
	// The call transport exists only after Runtime.Start registered the services, so the call
	// layer is built here, not while the stack is assembled (V2-FIELD-1: "v2 calls are off").
	n.applyLinkCopy(ctx, s) // the copy that came with a device link, once
	s.startCalls(ctx, n.Logger)
	s.startNames()
	n.startLAN(s)
	n.v2s = s
	n.AttachV2(s.ap)
	n.AttachV2Messenger(s.ap)
	if s.calls != nil {
		n.AttachV2Calls(s.calls)
		own, rt := s.calls.Self(), s.rt
		n.AttachV2CallNodes(func(d types.PeerID) (string, bool) {
			if d == own {
				return n.GetMyID(), true
			}
			account, ok := rt.NodeOfDevice([32]byte(d))
			return hex.EncodeToString(account[:]), ok
		})
		n.AttachV2CallNames(s.ap.CallName)
		n.AttachV2GroupCalls(s.ap)
		s.attachDoor()
		n.AttachClipGate() // the room's switch "clips" gates the export in the call layer (MSG-REWIND-1b)
	}
	s.runBootstrap(n.v2Dir(), n.Logger)
	// The keeper owns every retry: the bootstrap above only offers the signed update file.
	s.startKeeper(ctx, n.Logger, n.emitLinkState)
	n.startSiteList(s)
	s.st.Arm() // started: from here a full disk refuses writes
	return nil
}

// v2FreeSpace is how much room a disk has left; a test replaces it.
var v2FreeSpace = filexfer.FreeSpace

// exitBudget is how long a stop gives the words of leaving; the rest of the stop takes about a second.
const exitBudget = 4 * time.Second

// stopV2 stops the v2 runtime and releases everything it holds.
func (n *NodeApi) stopV2() {
	n.v2l.Lock()
	defer n.v2l.Unlock()
	n.stopV2Locked()
}

func (n *NodeApi) stopV2Locked() {
	s := n.v2s
	if s == nil {
		return
	}
	n.v2s = nil
	steps := node.NewStopSteps()
	// A call is part of the node, not a thing that outlives it: the calls of groups and rooms are
	// closed and the room is left while the transport still carries the word (CALLS-STOP-1). The
	// exit has a short budget of its own: a stop does not wait on a slow network.
	exitCtx, exitCancel := context.WithTimeout(context.Background(), exitBudget)
	if s.ap != nil {
		told := s.ap.EndCalls(exitCtx)
		// The word is queued in the chat outbox, which a timer works on: push it now, while the
		// sessions still carry it, to those it is for. What else waits in the outbox stays there: a stop
		// calls nobody for it.
		if s.rt != nil && s.rt.Chat() != nil {
			s.rt.Chat().Flush(exitCtx, told)
		}
	}
	steps.Done("leave_words")
	if s.calls != nil {
		_ = s.calls.Stop()
	}
	exitCancel()
	steps.Done("calls")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	s.cancel()
	if s.lan != nil {
		s.lan.Stop()
	}
	n.lan.stack.CompareAndSwap(s, nil)
	steps.Done("lan")
	if s.keep != nil {
		s.keep.Stop()
	}
	steps.Done("entry_memory")
	_ = s.ap.Stop(ctx)
	steps.Done("app_and_runtime")
	s.wg.Wait()
	steps.Done("tasks")
	n.v2storeClose = s.close()
	steps.Done("store_and_keys")
	steps.Log(n.Logger, "v2 runtime: stopped")
}

// restartV2 rebuilds the runtime from the saved settings (a new access mode applies this way).
func (n *NodeApi) restartV2() error {
	n.v2l.Lock()
	defer n.v2l.Unlock()
	if n.v2s == nil {
		return nil
	}
	prev := n.v2s.mode
	n.stopV2Locked()
	err := n.startV2Locked()
	if err != nil {
		// the new mode did not start: go back to the old one, so the facade is not left without a network
		n.v2force = prev
		if err2 := n.startV2Locked(); err2 != nil {
			n.Logger.Error("v2 runtime: the old mode did not start either", "err", err2)
		}
		n.v2force = ""
	}
	return err
}

// close releases what the stack holds and says how long the store took to close.
func (s *v2Stack) close() (storeClose time.Duration) {
	if s.ap != nil {
		s.ap.SetWindowOpen(false) // the checks of active groups stop with the stack
	}
	if s.ids != nil {
		s.ids.Close()
		s.ids = nil
	}
	if s.st != nil {
		began := time.Now()
		_ = s.st.Close()
		storeClose = time.Since(began)
		s.st = nil
	}
	if s.device != nil {
		s.device.Destroy()
		s.device = nil
	}
	if s.account != nil {
		s.account.Destroy()
		s.account = nil
	}
	return storeClose
}

// v2App is the application layer of the running v2 runtime, nil when none runs.
func (n *NodeApi) v2App() *app.App {
	n.v2l.Lock()
	defer n.v2l.Unlock()
	if n.v2s == nil {
		return nil
	}
	return n.v2s.ap
}

// V2Running reports whether a v2 runtime is up.
func (n *NodeApi) V2Running() bool {
	n.v2l.Lock()
	defer n.v2l.Unlock()
	return n.v2s != nil
}

// v2Ingested counts the peer cards the app layer took from a knock answer (tests).
func (n *NodeApi) v2Ingested() int {
	n.v2l.Lock()
	defer n.v2l.Unlock()
	if n.v2s == nil {
		return 0
	}
	return int(n.v2s.ingested.Load())
}

func (n *NodeApi) v2Dir() string {
	dir, err := n.node.V2DataDir()
	if err != nil {
		return ""
	}
	return dir
}

// ---- building the stack ------------------------------------------------------------------------------------

func loadV2Settings(dir string) (v2Settings, error) {
	var s v2Settings
	raw, err := os.ReadFile(filepath.Join(dir, v2SettingsFile))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if len(raw) > maxV2Settings {
		return s, errors.New("v2 settings: file too large")
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, fmt.Errorf("v2 settings: %w", err)
	}
	return s, nil
}

// releaseConfig resolves the source of the entry-list update (SURV-4): the release keys the profile
// names, else the build's, and the https mirrors of the release page in the order to try. Limits:
// the release key set is 2 to 5 keys (objects.md §9), and at most maxReleaseMirrors mirrors.
// A mistyped key or a non-https mirror is an error: the keys are the trust root, and a manager
// silently left off would look like a build without keys.
func releaseConfig(set releaseSetting, hook []keys.AKey) ([]keys.AKey, []string, error) {
	var ks []keys.AKey
	switch {
	case len(hook) > 0:
		// the test edge (v2Hooks.ReleaseKeys): a build never sets it
		ks = append([]keys.AKey(nil), hook...)
	case len(set.Keys) > 0:
		for i, s := range set.Keys {
			k, err := releasekeys.ParseKey(strings.TrimSpace(s))
			if err != nil {
				return nil, nil, fmt.Errorf("key %d: %w", i+1, err)
			}
			ks = append(ks, k)
		}
	default:
		// the keys compiled into the build (T4.5/T12.4e); empty in an OSS source build
		ks = append([]keys.AKey(nil), bootstrap.ReleaseKeys...)
	}
	if len(ks) != 0 && (len(ks) < 2 || len(ks) > 5) {
		return nil, nil, fmt.Errorf("%d keys: a release key set is 2 to 5 keys", len(ks))
	}
	if len(set.Mirrors) > maxReleaseMirrors {
		return nil, nil, fmt.Errorf("%d mirrors, limit %d", len(set.Mirrors), maxReleaseMirrors)
	}
	var sites []string
	for _, s := range set.Mirrors {
		u, err := url.Parse(strings.TrimSpace(s))
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return nil, nil, errors.New("a mirror must be an https URL")
		}
		sites = append(sites, u.String())
	}
	return ks, sites, nil
}

// v2DeviceListRaw is the record of the signed device list this profile hands out, in the store of node.PublishNamespace:
// the runtime keeps its own list under the same key, so the list in the card and the one in the DHT are one.
const v2DeviceListRaw = "devices"

// ownDeviceList returns the device list of this profile: the one kept from an earlier start while it lists this device
// and has time left, signed again with the same devices when it is about to end, and otherwise a list that holds this
// device beside the devices of the account it knows (MULTIDEVICE-1): a second device with the same phrase is added, it does
// not replace the first. The number is above that of the list read (identity.IssueDeviceList).
func ownDeviceList(kv store.KV, account *identity.Account, device *identity.Device, now time.Time) ([]byte, error) {
	return node.StartupDeviceList(kv, account, device, now)
}

func zero(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func (n *NodeApi) buildV2() (*v2Stack, error) {
	dir, err := n.node.V2DataDir()
	if err != nil {
		return nil, err
	}
	set, err := loadV2Settings(dir)
	if err != nil {
		return nil, err
	}
	var relSet releaseSetting
	if set.Release != nil {
		relSet = *set.Release
	}
	relKeys, relSites, err := releaseConfig(relSet, n.v2h.ReleaseKeys)
	if err != nil {
		return nil, fmt.Errorf("v2 settings: release: %w", err)
	}
	rulesKey, err := routeRulesKey(relSet, akeyBytes(relKeys)...)
	if err != nil {
		return nil, fmt.Errorf("v2 settings: release: %w", err)
	}
	userNet, err := netClassOf(set.NetClass)
	if err != nil {
		return nil, fmt.Errorf("v2 settings: %w", err)
	}
	key, chain, err := n.node.V2Master()
	if err != nil {
		return nil, err
	}
	account, err := identity.FromMaster(key, chain, identity.DefaultAccount)
	zero(key)
	zero(chain)
	if err != nil {
		return nil, err
	}
	s := &v2Stack{account: account}
	ok := false
	defer func() {
		if !ok {
			s.close()
		}
	}()

	prof := node.DefaultProfile(node.PlatformDesktop)
	prof.Roles = n.v2h.Roles
	cardFlags := v2api.CardFlags(prof.Roles)
	if v2PublishVolunteers && set.Volunteer != nil && set.Volunteer.On {
		cardFlags |= objects.FlagMailbox
	}
	s.st, err = store.Open(store.Options{Dir: store.Path(dir), Key: account.StorageKey(), MemCapMB: prof.MemCapMB, Log: n.Logger, FreeSpace: v2FreeSpace, ArmLater: true})
	if err != nil {
		return nil, fmt.Errorf("open the v2 store: %w", err)
	}
	if s.device, err = v2api.DeviceKeys(s.st.Store(v2DeviceNS), v2DeviceKey, false); err != nil {
		return nil, fmt.Errorf("device keys: %w", err)
	}
	devices, err := ownDeviceList(s.st.Store(node.PublishNamespace), account, s.device, time.Now())
	if err != nil {
		return nil, err
	}
	clkCfg := clock.Config{}
	if proxy, allowed := n.clockProxy(); allowed {
		clkCfg = clock.StartupConfig(proxy, ownHTTPTimeout)
	}
	clk, err := clock.New(clkCfg)
	if err != nil {
		return nil, err
	}
	s.dir = dir
	s.log = n.Logger
	s.boot = openV2Bootstrap(dir, set.Bootstrap, n.v2ListKeys(), relKeys, s.st.Store("v2/bootstrap"), n.v2Anonymous(), clk.Now, n.Logger)

	// the mode saved by the last SetMode decides how the cards are built
	appKV := s.st.Store(v2AppNS)
	if err := n.takeV2AccessChoice(appKV); err != nil {
		return nil, err
	}
	s.mode = app.ModePublic
	if v, err := appKV.Get([]byte("mode")); err == nil && app.Mode(v) == app.ModeHidden {
		s.mode = app.ModeHidden
	}
	if n.v2force != "" {
		// a restart that failed goes back to the mode that ran before it, and saves it again
		s.mode = n.v2force
		_ = appKV.Put([]byte("mode"), []byte(s.mode))
	}

	// listeners: the hook (tests), else the settings, else none (a client behind its NAT)
	var carriers []carrier.Listener
	var cardLs []cards.Listener
	var sources []node.ListenerSource // the node's own socket: contacts and invitations answer on it
	// Hole punching leaves from the socket of the node's listener (T6.2); a node without one punches
	// from a socket of its own, whose port alone the router is asked to forward (services.md §6.4).
	punch := &node.Noise3Punch{}
	var punchNet node.PunchNetwork = punch
	if n.v2h.Listen == nil && set.Listen == "" {
		punchNet = &node.PunchSocket{MapPort: true}
	}
	var local []netip.Addr
	shapeProfile, err := shape.Builtin(shape.IDDefaultUDP)
	if err != nil {
		return nil, err
	}
	var maskPriv []byte
	if err := s.device.Masking().WithPrivate(func(b []byte) error { maskPriv = append([]byte(nil), b...); return nil }); err != nil {
		return nil, err
	}
	defer zero(maskPriv)
	switch {
	case n.v2h.Listen != nil:
		carriers, cardLs = n.v2h.Listen(s.device)
	case set.Listen != "":
		host := strings.TrimSpace(set.Advertise)
		ap, err := netip.ParseAddrPort(set.Listen)
		if err != nil {
			return nil, fmt.Errorf("v2 settings: listen: %w", err)
		}
		if host == "" {
			return nil, errors.New("v2 settings: listen needs advertise (the host the cards name)")
		}
		cardLs = append(cardLs, cards.Listener{Suite: objects.SuiteNoise3, Host: host, Port: uint32(ap.Port()),
			Mask: s.device.Masking().Public(), Shape: &pb.ShapeProfile{Id: shape.IDDefaultUDP}})
		var mk noise3.MaskKey
		copy(mk.Private[:], maskPriv)
		sources = append(sources, node.Noise3Listener{Punch: punch, Addr: set.Listen, Masks: []noise3.MaskKey{mk}, Profile: shapeProfile,
			ReplayKV: s.st.Store("v2/carrier/noise3/replay"), LowPower: prof.LowPower})
		if a, err := netip.ParseAddr(host); err == nil {
			local = append(local, a.Unmap())
		}
	}
	// A node without a listener is reached through its entry node only (drafts/reach-card.md §2):
	// a property of the configuration, not a mode. Its cards are unlisted and name no address, so
	// the entry node never serves it by node ID, and it answers as a hidden node.
	reachOnly := len(cardLs) == 0
	visibility := v2api.Visibility(s.mode == app.ModeHidden, cardLs)
	builder, err := cards.New(cards.Config{
		Account: account.Public(), Device: s.device, HsKey: s.device.Handshake().Public(),
		Role: uint32(objects.RoleUser), Flags: cardFlags, Listeners: cardLs, Devices: devices,
		Release: "desktop/" + v2Version, Visibility: visibility, Clock: clk, KV: v2api.CardsKV{KV: s.st.Store("v2/node/cards")},
	})
	if err != nil {
		return nil, fmt.Errorf("card builder: %w", err)
	}

	// the manager of the invitations asks for the app by a function: it is built before Compose returns it
	var appMu sync.RWMutex
	var ap *app.App
	getApp := func() *app.App { appMu.RLock(); defer appMu.RUnlock(); return ap }

	// the app's own lookups (the release mirrors, the clock): through the proxy or the VPN exit, or
	// none in anonymous mode with no route out (the DHT and pex/2 stay as sources)
	httpClient := n.OwnHTTPClient()
	if n.v2h.HTTP != nil {
		httpClient = n.v2h.HTTP()
	}

	ncfg := node.Config{
		Account: account, Device: s.device, Cards: builder, Store: s.st, Clock: clk, Log: n.Logger,
		Profile: prof, Listeners: carriers, SharedAccessSources: sources, ExitShapeProfile: shapeProfile,
		LocalInfo: carrier.LocalInfo{Addrs: local},
		ChatDir:   n.v2h.ChatDir,
		// a relay of the signed list is reached by its card there, whatever a link says about it
		ListedRelay: s.boot.RelayCard,
		// the release manifest carries the signed entry list (T5.6); the keys and the mirrors of
		// the release page come from the profile settings, else the build's keys (SURV-4)
		ReleaseKeys:      relKeys,
		ReleaseSites:     relSites,
		RouteRulesKey:    rulesKey, // signed route rules of the manifest; none: not taken (SURV-8b)
		NetClass:         userNet,
		HTTP:             httpClient,
		ReleaseBootstrap: s.applyBootstrapList,
		Files:            true,
		// the voluntary mail server (K10), and whose servers may hold the own mail
		Volunteer:          volunteerRole(set.Volunteer, time.Now()),
		NoVolunteerAnchors: noVolunteerAnchors(n.node.Cfg),
		// what a server that holds mail takes (node.json "mailbox")
		MailboxTotalItems:       set.Mailbox.TotalItems,
		MailboxTotalBytes:       set.Mailbox.TotalBytes,
		MailboxQuotaItemsPerDay: set.Mailbox.QuotaItemsPerDay,
		MailboxQuotaBytesPerDay: set.Mailbox.QuotaBytesPerDay,
		RelayPerSession:         set.Relay.PerSession,
		RelayTotal:              set.Relay.Total,
	}
	// the access manager keeps the passes of the people who came in by an invitation; it needs the
	// listener the invitations are answered on (the first noise3 one). A hidden node cannot work without it.
	var mgr *access.Manager // the invitations of a node with a listener
	var invite *cards.Listener
	for i := range cardLs {
		if cardLs[i].Suite == objects.SuiteNoise3 {
			invite = &cardLs[i]
			break
		}
	}
	if invite == nil && s.mode == app.ModeHidden {
		return nil, errV2NoListen
	}
	barred := func(nd [32]byte) bool { a := getApp(); return a != nil && a.IsBlocked(nd) }
	if invite != nil {
		mgr, err = access.New(access.Config{KV: s.st.Store(access.Namespace), Cards: builder,
			ContactsKey: s.device.Masking(), Listeners: []cards.Listener{*invite}, Barred: barred,
			SharedListener: len(sources) > 0})
		if err != nil {
			return nil, fmt.Errorf("access manager: %w", err)
		}
		ncfg.AccessListener = n.v2h.AccessListener // tests; a real socket takes the invitation keys itself
	}
	downloads := n.node.DownloadDir()
	if downloads == "" {
		downloads = filepath.Join(dir, "files")
	}
	c, err := v2api.Compose(v2api.ComposeConfig{
		Node: ncfg,
		// direct paths (WIRE-1): the observed address, the punch socket, and who may learn ours
		Features: node.AppFeatures(),
		PunchNet: punchNet,
		Direct: node.DirectPolicy{Peer: func(nd [32]byte) bool {
			a := getApp()
			return a != nil && a.MayLearnAddress(nd)
		}},
		OnConfig:  n.v2h.OnConfig,
		Access:    mgr,
		ReachOnly: reachOnly,
		// the user's country choice outranks GeoIP
		Country: set.Country,
		Dialer:  n.v2h.Dialer,
		Kick:    s.kickPublish,
		ChatDir: n.v2h.ChatDir,
		// the entry node of a link: into new links, and out of the redeemed ones
		EntryLine:         s.boot.ShareLine,
		UseEntry:          func(ctx context.Context, line string) { s.entry().UseLinkLine(ctx, line) },
		Log:               n.Logger,
		EntryNeedsConsent: s.boot.NeedsConsent,
		App: app.Config{
			Store: appKV, Mode: s.mode, Version: v2Version, CallPeer: types.PeerID(s.device.ID()),
			FileDir: downloads, DiskDir: s.st.Dir(), FileFree: v2FreeSpace,
			// the Storage screen: the conversation log lives inside the database folder
			StorageDirs: []app.StorageDir{{Kind: app.StorageDB, Path: s.st.Dir()}},
			HistoryKV:   s.st.Store("v2/app/convs"),
			// the https form of space invitations: the page the contact links use too
			JoinHost: objects.JoinPageOf(set.JoinPage),
			// the desktop as the main device of a link: the new device gets the root of this account
			LinkRoot: n.v2LinkRoot,
			// and only to the one who knows the app password, asked again at the yes
			LinkAuth:     n.v2LinkAuth,
			TakeOverAuth: n.v2LinkAuth,
		},
		FetchFiles: true,
		OnIngest:   func() { s.ingested.Add(1) },
		VoiceRooms: true,
	})
	if err != nil {
		return nil, err
	}
	rt, a := c.Runtime, c.App
	s.rt, s.ids, s.ap = rt, c.IDs, a
	appMu.Lock()
	ap = a
	appMu.Unlock()
	// network.call_route applies to v2 sessions too: media goes direct, through a relay, or as
	// the setting says (a proxy still forces a relay when the runtime starts).
	if r, err := route.Parse(n.node.Cfg.Network.CallRoute); err == nil {
		rt.SetCallRoute(r)
	}

	ok = true
	return s, nil
}

// startCalls builds the call layer over the runtime's call transport. The transport is created by
// Runtime.Start when it registers call/2, so this must run after app.Start; building it earlier
// left calls off for the whole session. The context is the node's lifecycle: a room ends with it.
func (s *v2Stack) startCalls(ctx context.Context, log *slog.Logger) {
	if s.rt == nil || s.device == nil {
		return
	}
	c, err := app.NewCalls(app.CallsConfig{Host: s.rt, Signer: v2api.DeviceSigner(s.device), Self: types.PeerID(s.device.ID())})
	if err != nil {
		if log != nil {
			log.Warn("v2 calls are off", "err", err)
		}
		return
	}
	c.SetLifecycle(ctx)
	c.EnableSign(s.ap)               // CALL-SIGN-1: members announce their signing keys, the call layer checks a coordinator's list against them
	c.EnableStage(s.ap)              // MSG-STAGE-1: the app tells the call layer who may speak in a stage
	c.EnableWhisper(s.ap)            // whisper of a voice room: off when the host or the build cannot do it
	s.ap.SetInCall(c.Manager().Busy) // the history sync between own devices waits during a call
	s.calls = c
}

// runBootstrap applies a signed list update that came with the release manifest. Dialing is the
// keeper's job (v2_keepalive.go): it repeats the entries while no live sessions remain. Only
// counts are logged: never an address, a card or a list line.
func (s *v2Stack) runBootstrap(dir string, log *slog.Logger) {
	if s.boot == nil {
		return
	}
	if dir != "" {
		if ok, err := s.boot.OfferFile(filepath.Join(dir, v2BootstrapUpdate)); err != nil {
			if log != nil {
				log.Warn("v2 bootstrap: the signed list update was refused", "err", err)
			}
		} else if ok && log != nil {
			log.Info("v2 bootstrap: signed list updated", "seq", s.boot.Seq())
		}
	}
}

// v2LinkState is the connection state the network backend reports. A stack without a keeper (a
// facade built by a test, or a runtime that is not running) leaves the state empty: the backend
// then derives it from the app's session count.
func (n *NodeApi) v2LinkState() v2LinkStatus {
	n.v2l.Lock()
	s := n.v2s
	n.v2l.Unlock()
	if s == nil || s.keep == nil {
		return v2LinkStatus{}
	}
	return s.keep.Status()
}

// AccessNoListenCode names ErrAccessNoListen for a screen: stable, whatever the words say.
const AccessNoListenCode = "access-no-listen"

// ErrAccessNoListen refuses the hidden mode on a node with no address to answer invitations on.
var ErrAccessNoListen error = &v2UserError{Msg: "Скрытый режим требует адреса для приглашений в настройках сети"}

// v2CheckMode refuses a mode the runtime cannot run in before it is saved: a hidden node needs the
// address its invitations are answered on.
func (n *NodeApi) v2CheckMode(m app.Mode) error {
	if m != app.ModeHidden || !n.V2Running() {
		return nil
	}
	return n.v2CanHide()
}

// v2CanHide refuses the hidden mode on a node with no address for its invitations.
func (n *NodeApi) v2CanHide() error {
	if n.v2h.Listen != nil {
		return nil
	}
	set, err := loadV2Settings(n.v2Dir())
	if err != nil || set.Listen == "" {
		return ErrAccessNoListen
	}
	return nil
}

// chooseV2Access keeps the choice of the welcome screen for the first start. It is refused here, not at that start,
// when the node could not run in it.
func (n *NodeApi) chooseV2Access(mode string) error {
	m := app.Mode(strings.TrimSpace(mode))
	if m != app.ModePublic && m != app.ModeHidden {
		return &v2UserError{Msg: "Этот режим доступа недоступен в протоколе 2"}
	}
	if m == app.ModeHidden {
		if err := n.v2CanHide(); err != nil {
			return err
		}
	}
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return saveSettingsLocked(n.node.Cfg, func(p *persistedSettings) { p.V2AccessChoice = string(m) })
}

// takeV2AccessChoice moves the choice of the welcome screen into the store of the runtime, once.
func (n *NodeApi) takeV2AccessChoice(appKV store.KV) error {
	m := app.Mode(savedSettings(n.node.Cfg).V2AccessChoice)
	if m != app.ModePublic && m != app.ModeHidden {
		return nil
	}
	if err := appKV.Put([]byte("mode"), []byte(m)); err != nil {
		return fmt.Errorf("save the access mode: %w", err)
	}
	settingsMu.Lock()
	defer settingsMu.Unlock()
	if err := saveSettingsLocked(n.node.Cfg, func(p *persistedSettings) { p.V2AccessChoice = "" }); err != nil {
		return fmt.Errorf("save the settings: %w", err)
	}
	return nil
}

// kickPublish stores the own DHT records now (a new peer is in the routing table).
func (s *v2Stack) kickPublish() {
	rt, ctx := s.rt, s.ctx
	if rt == nil || ctx == nil || ctx.Err() != nil {
		return
	}
	cl := rt.DHT()
	if cl == nil {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		cl.PublishNow()
		cl.Step(ctx)
	}()
}
