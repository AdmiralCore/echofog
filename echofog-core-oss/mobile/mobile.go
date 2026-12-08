// Package mobile is the thin gomobile binding of the EchoFog v2 core (platforms.md §1.1). It is
// the only package a mobile app imports and exposes only types gomobile can bind: strings,
// numbers and a callback interface.
//
// It builds the same stack as the desktop (runtime, links, conversations, groups) as an
// internal/v2/app.App and offers it through Start, Stop, Call (JSON commands), the OnEvent callback,
// NetworkChanged and Background (T12.1). Dial is kept from the canary of T12.6: it proves a
// reality2-quic session works inside a library that has no main package.
//
// The package reads no environment variables, no fixed paths and no current directory: the app
// passes the data directory and every flag in the configuration JSON.
package mobile

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/filexfer"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/clock"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/echofog/echofog-core/mobile/internal/bridge"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"github.com/echofog/echofog-core/pkg/logging"
)

// version is the binding version.
const version = "v2-mobile-1"

// Version returns the version of the binding.
func Version() string { return version }

// Callbacks are implemented by the app (platforms.md §1.1, §2).
type Callbacks interface {
	// Protect is called with every peer socket descriptor before use, so the core's traffic
	// bypasses the app's own VpnService. A non-nil error refuses the socket.
	Protect(fd int) error
	// LocalAddrs returns the device's addresses, one IP literal per line. It replaces
	// net.Interfaces, which Android 11+ blocks.
	LocalAddrs() string
	// NearbyNetwork names the Wi-Fi network nearby contacts may be looked for on, as JSON
	// {"id","name","index","address","prefix"} (IPv4); "" when there is none or the app is not on screen. The id is
	// the same each time the phone is on the same network; one that starts with "tmp:" is not remembered.
	NearbyNetwork() string
	// BindNearby ties a socket of nearby contacts to that Wi-Fi network (Network.bindSocket). A non-nil error
	// refuses the socket.
	BindNearby(fd int) error
	// NearbyListening says whether the core has a socket of nearby contacts open: only then does the host let
	// multicast in, which costs battery.
	NearbyListening(open bool)
	// OnEvent receives one event as a JSON object (events.go). It is called from one goroutine, in
	// order; a slow callback loses the oldest events, never blocks the core.
	OnEvent(eventJSON string)
}

// SecretStore wraps and unwraps a secret with the platform keystore (Android Keystore, iOS
// Keychain; platforms.md §2 secret_store). The entropy is mixed in, so a blob sealed for one
// purpose does not open for another.
type SecretStore interface {
	Wrap(secret, entropy []byte) ([]byte, error)
	Unwrap(blob, entropy []byte) ([]byte, error)
}

// config is the JSON the app passes to Start.
type config struct {
	// DataDir is the writable directory for the store. Required.
	DataDir string `json:"data_dir"`
	// Mnemonic is the BIP-39 recovery phrase; empty creates a throwaway account.
	Mnemonic string `json:"mnemonic"`
	// Platform is android (default) or ios.
	Platform string `json:"platform"`
	// LowPower, Metered and MemCapMB override the profile (platforms.md §2).
	LowPower bool `json:"low_power"`
	Metered  bool `json:"metered"`
	MemCapMB int  `json:"mem_cap_mb"`
	// Ephemeral makes a throwaway account that is kept nowhere (tests, hosts); without it and without a
	// Mnemonic the account is kept sealed by the SecretStore.
	Ephemeral bool `json:"ephemeral"`
	// Background is the lifecycle state to start in (Background's values); empty is foreground. A
	// scheduled job starts a node nobody looks at: it must not open sessions before it is told so.
	Background string `json:"background"`
}

// instance is one running node.
type instance struct {
	rt      *node.Runtime
	store   *store.Store
	account *identity.Account
	device  *identity.Device
	clock   *clock.Clock
	cards   *cards.CardBuilder
	app     *app.App
	ev      *pump
	cb      Callbacks
	ids     *store.IDs
	cancels []func()
	// outbox is where the host puts the copies of the files to send (files_outbox.go).
	outbox string
	// dataDir is the directory of the profile (revoked.go).
	dataDir string
	// files is where the received files are kept; the host may be told of one of them (files_save.go).
	files string
	// privacy is the choice of who may write and call (screens_privacy.go).
	privacy *privacySetting
	// msgs is the shared backend of chats and spaces.
	msgs *v2api.MsgBackend
	// methods is the allow list of the generic call (Call with a JSON array): the screens of a first
	// run (screens.go). A nil table refuses every name.
	methods *bridge.Table
	// wanted is the state Background asked for, fetching the fetches in flight (delivery.go).
	stateMu  sync.Mutex
	wanted   node.Background
	fetching int
	// boot is the list of the user's entry nodes, entry the service over it and the runtime, keeper
	// what keeps a session with an entry node (entry.go).
	boot   *bootstrap.Manager
	entry  *v2api.Entry
	keeper *v2api.Keeper
	// nearby is looking for contacts on the local network (lan.go).
	nearby lanSide
	// life is held for reading by every call that touches the instance and for writing by stop, so
	// the store, the account and the device are never closed under a running command.
	life   sync.RWMutex
	closed bool

	// calls and callb are the calls of two, from start to stop; callEnd ends them (calls.go).
	calls   *app.Calls
	callb   *v2api.CallBackend
	callEnd func()
}

// countryOf is the GeoIP lookup of the carrier plan. The canary has no database yet (T2.7 data
// reaches the binding with T12.1), so every address counts as across a border, which keeps
// noise3 off; tests that need it replace the function.
var countryOf = func(netip.Addr) (string, bool) { return "", false }

var (
	mu  sync.Mutex
	cur *instance
	// stopping is open while a Stop closes a node, and nil otherwise. mu is not held meanwhile, so
	// a call that comes then is refused at once instead of waiting for the calls in flight.
	stopping chan struct{}
)

// lockIdle takes mu once no Stop is closing a node.
func lockIdle() {
	mu.Lock()
	for stopping != nil {
		done := stopping
		mu.Unlock()
		<-done
		mu.Lock()
	}
}

// Start parses configJSON and starts the node. Only one node runs at a time; a node that is being
// stopped is closed first.
func Start(configJSON string, cb Callbacks, ss SecretStore) error {
	lockIdle()
	defer mu.Unlock()
	if cur != nil {
		return errors.New("mobile: already started")
	}
	var cfg config
	if err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return fmt.Errorf("mobile: config: %w", err)
	}
	if cfg.DataDir != "" {
		startLogs(cfg.DataDir)
	}
	inst, err := openFull(cfg, cb, ss, nil)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := inst.start(ctx); err != nil {
		inst.close()
		return fmt.Errorf("mobile: start: %w", err)
	}
	cur = inst
	return nil
}

// start starts the runtime through the app layer, and the keeper of the entry node.
func (i *instance) start(ctx context.Context) error {
	if err := i.app.Start(ctx); err != nil {
		return err
	}
	i.startCalls()
	i.startKeeper()
	i.startNearby()
	i.takeLinkCopy() // the copy that came with a device link, once
	i.store.Arm()
	return nil
}

// freeSpace is how much room a disk has left; a test replaces it.
var freeSpace = filexfer.FreeSpace

// Stop stops the node and closes the store. It is safe to call when nothing runs. When it returns,
// also after waiting for another Stop, the node is closed.
func Stop() error {
	lockIdle()
	inst := cur
	if inst == nil {
		mu.Unlock()
		return nil
	}
	cur = nil
	done := make(chan struct{})
	stopping = done
	mu.Unlock()
	defer func() {
		mu.Lock()
		stopping = nil
		mu.Unlock()
		close(done)
	}()
	return inst.stop()
}

// stop waits for the calls in flight (use), then stops the app and closes the store. A call that
// arrives after it finds the instance closed.
func (i *instance) stop() error {
	i.life.Lock()
	defer i.life.Unlock()
	i.closed = true
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	i.stopCalls()
	i.stopNearby()
	err := i.app.Stop(ctx)
	i.close()
	return err
}

// Dial opens a session to the node named by a card and returns the result as JSON. cardJSON is
// {"envelope": "<base64 signed card>"}. It is the canary's proof that the carrier works inside
// the library.
func Dial(cardJSON string) (string, error) {
	inst, release, err := use()
	if err != nil {
		return "", err
	}
	defer release()
	return inst.dial(cardJSON)
}

func (i *instance) dial(cardJSON string) (string, error) {
	var doc struct {
		Envelope string `json:"envelope"`
	}
	if err := json.Unmarshal([]byte(cardJSON), &doc); err != nil {
		return "", fmt.Errorf("mobile: card: %w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(doc.Envelope)
	if err != nil {
		return "", fmt.Errorf("mobile: card envelope: %w", err)
	}
	card, err := objects.VerifyCard(raw, i.clock.Now())
	if err != nil {
		return "", fmt.Errorf("mobile: card: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	peer, sess, err := i.rt.Session(ctx, node.DeviceID(card.DeviceID), node.DialOpt{Card: card})
	if err != nil {
		return "", err
	}
	rtt, err := sess.Ping(ctx)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(map[string]any{
		"peer_device_id": hex.EncodeToString(peer.Device[:]),
		"rtt_ms":         float64(rtt) / float64(time.Millisecond),
	})
	return string(b), err
}

// hostListeners supplies the listeners of a node once its device keys exist. It is for the host
// side of tests; Start passes nil (a mobile node runs no public listener).
type hostListeners func(*identity.Device) ([]cards.Listener, []node.ListenerSource, error)

// open builds a node without starting it (tests: no keystore).
func open(cfg config, cb Callbacks, host hostListeners) (*instance, error) {
	return openFull(cfg, cb, nil, host)
}

// openFull builds a node and its app layer without starting them.
func openFull(cfg config, cb Callbacks, ss SecretStore, host hostListeners) (inst *instance, err error) {
	if strings.TrimSpace(cfg.DataDir) == "" {
		return nil, errors.New("mobile: data_dir is required")
	}
	platform := node.Platform(cfg.Platform)
	switch platform {
	case "":
		platform = node.PlatformAndroid
	case node.PlatformAndroid, node.PlatformIOS, node.PlatformServer, node.PlatformDesktop:
	default:
		return nil, fmt.Errorf("mobile: unknown platform %q", cfg.Platform)
	}
	prof := node.DefaultProfile(platform)
	prof.LowPower, prof.Metered = cfg.LowPower, cfg.Metered
	if cfg.MemCapMB > 0 {
		prof.MemCapMB = cfg.MemCapMB
	}
	var local []netip.Addr
	if cb != nil {
		prof.Protect = func(fd uintptr) error { return cb.Protect(int(fd)) }
		prof.LocalAddrs = func() []netip.Addr { return parseAddrs(cb.LocalAddrs()) }
		prof.BindLAN = func(fd uintptr) error { return cb.BindNearby(int(fd)) }
		local = prof.LocalAddrs()
	}

	// built, not the result: "return nil, err" clears the result before the deferred call runs, and
	// the store would stay open, so that no Start of this process could open it again
	built := &instance{cb: cb}
	inst = built
	defer func() {
		if err != nil {
			built.close()
			inst = nil
		}
	}()

	if inst.account, err = loadAccount(cfg, ss); err != nil {
		return nil, err
	}
	if inst.store, err = store.Open(store.Options{
		Dir:      store.Path(cfg.DataDir),
		Key:      inst.account.StorageKey(),
		MemCapMB: prof.MemCapMB,
		// phones run full: writes stop before badger would meet a disk with no room (armed once started)
		FreeSpace: freeSpace,
		ArmLater:  true,
	}); err != nil {
		return nil, fmt.Errorf("mobile: store: %w", err)
	}
	if !cfg.Ephemeral {
		if err = applyRestored(cfg.DataDir, inst.store); err != nil {
			return nil, fmt.Errorf("mobile: restore: %w", err)
		}
		if err = applyLinkSeed(cfg.DataDir, ss, inst.store); err != nil {
			return nil, fmt.Errorf("mobile: link: %w", err)
		}
	}
	if inst.device, err = v2api.DeviceKeys(inst.store.Store(deviceNS), deviceKey, cfg.Ephemeral); err != nil {
		return nil, fmt.Errorf("mobile: device: %w", err)
	}
	var listeners []cards.Listener
	var sources []node.ListenerSource
	if host != nil {
		if listeners, sources, err = host(inst.device); err != nil {
			return nil, err
		}
	}
	// the list holds this device beside the others the profile knows of (MULTIDEVICE-1); the runtime keeps the same record
	devices, err := node.StartupDeviceList(inst.store.Store(node.PublishNamespace), inst.account, inst.device, time.Now())
	if err != nil {
		return nil, fmt.Errorf("mobile: device list: %w", err)
	}
	if inst.clock, err = clock.New(clock.StartupConfig(nil, 30*time.Second)); err != nil {
		return nil, err
	}
	role := uint32(objects.RoleUser)
	if platform == node.PlatformServer {
		role = objects.RoleServer
	}
	flags := v2api.CardFlags(prof.Roles)
	// A node that listens for nobody (a phone) has no public card; people reach it through its entry
	// node (drafts/reach-card.md), as the desktop does.
	visibility := v2api.Visibility(false, listeners)
	builder, err := cards.New(cards.Config{
		Account:    inst.account.Public(),
		Device:     inst.device,
		HsKey:      inst.device.Handshake().Public(),
		Role:       role,
		Flags:      flags,
		Listeners:  listeners,
		Devices:    devices,
		Release:    "mobile/" + version,
		Visibility: visibility,
		Clock:      inst.clock,
		KV:         v2api.CardsKV{KV: inst.store.Store("v2/node/cards")},
	})
	if err != nil {
		return nil, fmt.Errorf("mobile: card builder: %w", err)
	}
	inst.cards = builder
	if err := inst.compose(cfg, prof, local, sources, ss); err != nil {
		return nil, err
	}
	if inst.methods, err = inst.screenMethods(); err != nil {
		return nil, err
	}
	if cfg.Background != "" {
		if err := inst.setState(node.Background(cfg.Background)); err != nil {
			return nil, fmt.Errorf("mobile: config: %w", err)
		}
	}
	return inst, nil
}

// onNodeConfig sees the node configuration just before the runtime is built (tests only; nil in the app).
var onNodeConfig func(*node.Config)

// compose builds the runtime and the app layer over it with the wiring the desktop uses (pkg/api/v2api):
// the chat events, the access manager of a node without a listener, the country the user chose, links,
// the group book, the conversation engine, files/2 both ways.
func (i *instance) compose(cfg config, prof node.Profile, local []netip.Addr, sources []node.ListenerSource, ss SecretStore) error {
	i.ev = newPump(i.cb)
	var amu sync.RWMutex
	var ap *app.App
	getApp := func() *app.App { amu.RLock(); defer amu.RUnlock(); return ap }
	sink := node.EventFunc(func(e node.Event) {
		i.ev.emit(nodeEvent(e))
		if a := getApp(); a != nil {
			a.Sink().Emit(e)
		}
	})
	if ss != nil {
		prof.SecretStore = protector{ss}
	}
	country, err := i.chosenCountry()
	if err != nil {
		return err
	}
	c, err := v2api.Compose(v2api.ComposeConfig{
		Node: node.Config{
			Account:         i.account,
			Device:          i.device,
			Cards:           i.cards,
			Store:           i.store,
			Clock:           i.clock,
			Profile:         prof,
			ListenerSources: sources,
			LocalInfo:       carrier.LocalInfo{Addrs: local},
			Country:         countryOf,
			Events:          sink,
			Files:           true,
		},
		// direct paths: a phone has no listener and punches from a socket of its own; it asks no
		// router to forward its port (platforms.md §2).
		Features: node.AppFeatures(),
		PunchNet: &node.PunchSocket{},
		Direct: node.DirectPolicy{Peer: func(nd [32]byte) bool {
			a := getApp()
			return a != nil && a.MayLearnAddress(nd)
		}},
		// without a listener people come in through the entry node, and the contact link is made from it
		ReachOnly: i.cards.Visibility() == cards.Hidden,
		Country:   country,
		OnConfig:  onNodeConfig,
		App: app.Config{
			Store: i.store.Store("v2/app"), Mode: app.ModePublic, Version: version,
			CallPeer: types.PeerID(i.device.ID()), FileDir: filepath.Join(cfg.DataDir, "files"),
			DiskDir: store.Path(cfg.DataDir), FileFree: freeSpace,
			FileLimits: app.FileLimits{GroupOfferTTL: groupOfferTTL},
			// the https form of space invitations: the build's join page (SPACE-WEBLINK-3)
			JoinHost: objects.JoinPageOf(""),
			// the root goes to a device being linked only on the person's yes (LinkConfirm), never to the page
			LinkRoot: func() ([]byte, error) { return linkRoot(cfg.DataDir, ss) },
			// and only after the host proved who holds the phone (LinkApprove)
			LinkAuth:     func(string) error { return linkOwner(time.Now()) },
			TakeOverAuth: func(string) error { return takeOverOwner(time.Now()) },
		},
		FetchFiles: true,
		VoiceRooms: true, // who is in a voice room: the calls tell it (PHONE-GROUP-CALL-1)
	})
	if err != nil {
		return fmt.Errorf("mobile: %w", err)
	}
	a := c.App
	amu.Lock()
	ap = a
	amu.Unlock()
	i.rt, i.app, i.ids = c.Runtime, a, c.IDs
	i.dataDir = cfg.DataDir
	i.outbox = filepath.Join(cfg.DataDir, "outbox")
	i.files = filepath.Join(cfg.DataDir, "files")
	kv := i.store.Store(mobileNS)
	i.privacy = openPrivacy(kv)
	a.SetMessagePolicy(i.privacy.writers)
	i.boot = openEntries(kv, i.store.Store("v2/bootstrap"), c.Runtime.Clock().Now)
	i.entry = v2api.NewEntry(v2api.EntryConfig{Runtime: c.Runtime, Boot: i.boot, Host: phoneHost{kv}})
	i.openNearby(kv)
	i.cancels = append(i.cancels,
		a.Subscribe(func(n app.Notice) { i.ev.emit(noticeEvent(n)) }),
		a.SubscribeChats(func(c app.ConvChange) {
			chatSubscriber(i, c, newsRules{now: i.clock.Now, alert: a.ChatAlert, blocked: blockedAuthors(a.Contacts, a.NodeOfPeer),
				show: a.NoticeShowText, who: authorName(a.Contacts, a.NodeOfPeer)})
		}),
		i.watchPresence(),
	)
	i.msgs = v2api.NewMsgBackend(a)
	i.msgs.SubscribeGroupEvents(func(e v2api.GroupEvent) {
		if j, ok := groupSignal(e); ok {
			i.ev.emit(j)
		}
	})
	i.msgs.OnMessageState(func(d v2api.MessageStateDTO) { i.ev.emit(messageStateEvent(d)) })
	i.cancels = append(i.cancels, func() { i.msgs.OnMessageState(nil) })
	i.cancels = append(i.cancels, func() { i.msgs.SubscribeGroupEvents(nil) }, i.watchFiles(a))
	i.cancels = append(i.cancels, func() { i.msgs.SubscribeGroupEvents(nil) })
	// who may call a phone is the contacts, until the phone has the setting
	i.msgs.WatchCalls(i.ring, func() string { return v2api.WhoContacts })
	i.cancels = append(i.cancels, func() { i.msgs.WatchCalls(nil, nil) })
	return nil
}

func (i *instance) close() {
	if i == nil {
		return
	}
	i.stopCalls()
	i.stopNearby()
	logging.Close()
	for _, c := range i.cancels {
		c()
	}
	i.cancels = nil
	if i.ev != nil {
		i.ev.close()
	}
	if i.store != nil {
		_ = i.store.Close()
		i.store = nil
	}
	if i.account != nil {
		i.account.Destroy()
		i.account = nil
	}
	if i.device != nil {
		i.device.Destroy()
		i.device = nil
	}
}

func parseAddrs(text string) []netip.Addr {
	var out []netip.Addr
	for _, line := range strings.Split(text, "\n") {
		if a, err := netip.ParseAddr(strings.TrimSpace(line)); err == nil {
			out = append(out, a)
		}
	}
	return out
}
