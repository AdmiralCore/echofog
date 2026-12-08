package node

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/network/handshake"

	"github.com/echofog/echofog-core/internal/network/bwprobe"
	"github.com/echofog/echofog-core/internal/network/exit_gateway"
	"github.com/echofog/echofog-core/internal/network/jitter"
	"github.com/echofog/echofog-core/internal/p2p/vpnmarket"

	"github.com/awnumar/memguard"
	"github.com/dgraph-io/badger/v4"
	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/congestion"
	"github.com/echofog/echofog-core/internal/crypto"
	"github.com/echofog/echofog-core/internal/dispatcher"
	"github.com/echofog/echofog-core/internal/network"
	"github.com/echofog/echofog-core/internal/network/access"
	"github.com/echofog/echofog-core/internal/network/mimicry"
	"github.com/echofog/echofog-core/internal/network/net_types"
	"github.com/echofog/echofog-core/internal/p2p/dht"
	"github.com/echofog/echofog-core/internal/p2p/gossip"
	"github.com/echofog/echofog-core/internal/p2p/holepunch"
	"github.com/echofog/echofog-core/internal/p2p/routing"
	"github.com/echofog/echofog-core/internal/p2p/swarm"
	"github.com/echofog/echofog-core/internal/protection/core/identity"
	"github.com/echofog/echofog-core/internal/scheduler"
	"github.com/echofog/echofog-core/internal/services"
	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/services/contacts"
	"github.com/echofog/echofog-core/internal/services/discovery"
	"github.com/echofog/echofog-core/internal/services/filexfer"
	"github.com/echofog/echofog-core/internal/services/messenger"
	"github.com/echofog/echofog-core/internal/storage"
	"github.com/echofog/echofog-core/internal/wallet/tonwallet"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/events"
	"github.com/echofog/echofog-core/pkg/logging"
)

type Node struct {
	ID     types.PeerID
	PubKey types.PeerPublicKey

	bundleNow chan struct{} // asks publishBundleLoop to publish at once (the mailbox relays changed)

	hookMu         sync.Mutex
	messengerHooks []func() // run once the messenger exists, before it receives anything

	IsReady bool

	// profileMu takes the operations on a closed database in turn; held is the one open for the operation under way
	// (profilestore.go)
	profileMu sync.Mutex
	held      atomic.Pointer[heldStore]
	// profileWait is how long a stop waits for such an operation; zero is profileStopWait.
	profileWait time.Duration

	userKey *memguard.Enclave

	identity *identity.ProtectedIdentity
	crypto   *crypto.CryptoEngine

	Cfg       *config.AppConfig
	Storage   storage.Storage
	Transport *network.QuicTransport
	// Net is what the swarm dials and accepts through: QUIC plus the TCP/TLS fallback
	Net            *network.FallbackTransport
	WS             *network.WSTransport // optional: reach this node behind a CDN, and dial ws:// peers
	Dispatcher     *dispatcher.Dispatcher
	Swarm          *swarm.Swarm
	DhtEngine      *dht.EchoFogDHT
	routingTable   *dht.RoutingTable
	NAT            *routing.NATManager
	HolePunch      *holepunch.Service // direct connections between peers behind NATs
	directMu       sync.Mutex
	directTried    map[types.PeerID]time.Time // peers reached through a relay: last try at a direct link
	RelayServer    *routing.RelayServer
	RelayClient    *routing.RelayClient
	MailboxManager *messenger.MailboxManager
	Scheduler      *scheduler.TaskScheduler
	EventBus       *events.Bus
	Services       *services.ServiceManager

	Discovery    *discovery.DiscoveryService
	Messenger    *messenger.MessageBroker
	Contact      *contacts.ContactService
	MDNS         *discovery.MDNSService
	CallManager  *call.CallManager
	TonWallet    *tonwallet.Wallet
	Support      *tonwallet.Support // voluntary project share of traffic payments
	exitLedger   *exit_gateway.Ledger
	exitVouchers *exit_gateway.VoucherBook // vouchers from clients' TON vaults, cashed in the background
	exitLedgerMu sync.Mutex
	BWProbe      *bwprobe.Prober
	ExitService  *exit_gateway.ExitService
	Access       *access.Gate     // who may reach this node (hidden and isolated modes)
	Passes       *access.Passbook // personal invitations of a hidden node (passes.go)
	Invites      *access.Keyring  // the secrets of the hidden nodes this node was invited to
	accessMode   atomic.Pointer[string]
	privacy      privacyHolder // who may write and call (see privacy.go)
	VPNMarket    *vpnmarket.Service
	Files        *filexfer.Service // files sent to and received from contacts and groups
	groupMember  atomic.Pointer[func(group string, peer types.PeerID) bool]

	Logger *slog.Logger

	bootMu sync.Mutex // Cfg.Network.BootstrapNodes is changed by the API while the node runs

	stopOnce sync.Once
	Ctx      context.Context
	Cancel   context.CancelFunc

	passesDirty atomic.Bool // traffic counted on passes, not yet saved (passes.go)

	// wideScanAt is when the wide search for a camouflage neighbour last ran (anti_dpi.go).
	wideScanAt time.Time
}

// logLevel is info, or what ECHOFOG_LOG_LEVEL says (debug, info, warn, error): for finding out why
// two nodes do not connect.
func logLevel() slog.Level {
	var l slog.Level
	if err := l.UnmarshalText([]byte(os.Getenv("ECHOFOG_LOG_LEVEL"))); err != nil {
		return slog.LevelInfo
	}
	return l
}

func NewNode(parentCtx context.Context, cfg *config.AppConfig, nodeName string) *Node {
	if lvl := logLevel(); lvl < slog.LevelInfo {
		slog.SetLogLoggerLevel(lvl) // the package-level slog calls of the other packages
	}
	eventBus := events.NewBus()
	busLogHandler := events.NewEventLogHandler(eventBus, slog.LevelInfo)
	// One logging setup for the whole process: console, the event bus (live UI), an in-memory ring
	// and a file. Installed as the default slog handler, so every package's slog call is captured,
	// and the Logs view can show and export it. See pkg/logging.
	// The log file is opt-in through ECHOFOG_LOG_FILE so unit tests (which spin up many nodes)
	// do not all fight over one file; the node binary and the desktop app set it. "off" disables
	// it explicitly. The in-memory ring and the event bus are always on.
	logFile := os.Getenv("ECHOFOG_LOG_FILE")
	if logFile == "off" {
		logFile = ""
	}
	// The profile's name is not put on every line (SEC-REST-1): it is often a person's name, and the log stays on
	// the computer.
	compositeLogger := logging.Setup(logging.Options{
		Level:    logLevel(),
		FilePath: logFile,
		Extra:    []slog.Handler{busLogHandler},
	})

	parentCtx, cancel := context.WithCancel(parentCtx)

	return &Node{
		Cfg:       cfg,
		Logger:    compositeLogger,
		EventBus:  eventBus,
		Ctx:       parentCtx,
		Cancel:    cancel,
		bundleNow: make(chan struct{}, 1),
	}
}

// tcpCamouflageCert returns the certificate the TCP fallback presents. It loads the operator's
// real certificate for their domain when configured (so an active prober sees a genuine HTTPS
// site), otherwise it generates a self-signed ECDSA certificate for the mimicked name. The
// node's ed25519 identity certificate cannot be reused: a Chrome TLS ClientHello offers no
// ed25519 signature algorithm, so the handshake would fail.
func (n *Node) tcpCamouflageCert() *tls.Certificate {
	if cf, kf := n.Cfg.AntiDPI.TLSCertFile, n.Cfg.AntiDPI.TLSKeyFile; cf != "" && kf != "" {
		cert, err := tls.LoadX509KeyPair(cf, kf)
		if err != nil {
			n.Logger.Error("failed to load anti_dpi TLS certificate; falling back to self-signed", "err", err)
		} else {
			return &cert
		}
	}
	cert, err := mimicry.GenerateCamouflageCert(n.Cfg.AntiDPI.TLSServerName)
	if err != nil {
		n.Logger.Error("failed to generate TCP camouflage certificate; TCP fallback disabled", "err", err)
		return nil
	}
	return &cert
}

// nodeBadgerOptions are the options of the node's database.
func nodeBadgerOptions(path string) badger.Options {
	opts := badger.DefaultOptions(path)
	opts.Logger = nil
	opts.ValueLogFileSize = 16 * 1024 * 1024
	opts.ValueThreshold = 64 * 1024
	opts.BaseTableSize = 8 * 1024 * 1024
	opts.MemTableSize = 8 * 1024 * 1024
	opts.BlockCacheSize = storage.DesktopBlockCacheSize // not badger's 256 MiB (INV-6b)
	return opts
}

func (n *Node) initDB() error {
	if n.Storage != nil {
		return nil
	}
	db, err := n.openDB()
	if err != nil {
		return err
	}
	n.Storage = db
	return nil
}

// opening is called at each opening of the node's database; a test counts them.
var opening = func() {}

// openDB opens the node's database, repairing it first when a killed process left it damaged.
func (n *Node) openDB() (storage.Storage, error) {
	opening()
	opts := nodeBadgerOptions(n.Cfg.Storage.DatabasePath)

	_ = os.MkdirAll(n.Cfg.Storage.DatabasePath, 0755)

	// a table left unwritten by a killed process would make badger panic on open
	if ids, backup, err := storage.RepairUnwrittenTables(n.Cfg.Storage.DatabasePath); err != nil {
		return nil, fmt.Errorf("the database is damaged and could not be repaired (%w); a copy is in %s", err, backup)
	} else if len(ids) > 0 {
		n.Logger.Warn("Database: removed tables that were never written (the app was closed while saving); the last moments may be missing",
			"tables", ids, "copy_before_repair", backup)
	}

	// a table whose end (its index) never reached the disk: rebuilt from its blocks
	if ids, backup, err := storage.RepairBrokenTables(n.Cfg.Storage.DatabasePath, storage.SalvageOptions{
		BaseTableSize: opts.BaseTableSize, BlockSize: opts.BlockSize, Compression: opts.Compression,
		BloomFalsePos: opts.BloomFalsePositive}); err != nil {
		return nil, fmt.Errorf("the database is damaged and could not be repaired (%w); a copy is in %s", err, backup)
	} else if len(ids) > 0 {
		n.Logger.Warn("Database: rebuilt tables whose end never reached the disk (the app or the computer went down while saving); the blocks the damage reached are missing",
			"tables", ids, "copy_before_repair", backup)
	}

	db, err := badger.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("failed to open badger db: %w", err)
	}
	return storage.NewBadgerStorage(db), nil
}

func (n *Node) IsRegistered() bool {
	// either is enough: nothing may register over a root file whose database is gone
	for _, path := range []string{filepath.Join(n.Cfg.Storage.DatabasePath, "MANIFEST"), rootFilePath(n.Cfg)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			return true
		}
	}
	return false
}

func (n *Node) Register(appPassword []byte, mnemonicPassphrase []byte) (string, error) {
	if n.IsRegistered() {
		return "", errors.New("node is already registered, please login")
	}

	if err := n.openForNewProfile(); err != nil {
		return "", err
	}

	idMgr := identity.NewProtectedIdentity(profileStore{n})

	mnemonic, err := idMgr.GenerateNewIdentity(mnemonicPassphrase)
	if err != nil {
		return "", fmt.Errorf("failed to generate identity: %w", err)
	}

	appPassCopy := make([]byte, len(appPassword))
	copy(appPassCopy, appPassword)
	if err = idMgr.Save(appPassCopy); err != nil {
		return "", fmt.Errorf("failed to save identity: %w", err)
	}

	if err = idMgr.Load(appPassword); err != nil {
		return "", fmt.Errorf("failed to load identity: %w", err)
	}

	n.identity = idMgr
	n.SetUserKey(appPassword)
	n.IsReady = true
	n.Logger.Info("New identity created successfully")

	mnemonicBytes, err := mnemonic.Show()
	if err != nil {
		return "", fmt.Errorf("failed to read generated mnemonic: %w", err)
	}

	return string(mnemonicBytes), nil
}

func (n *Node) Login(appPassword []byte) error {
	if !n.IsRegistered() {
		return errors.New("node is not registered, please register first")
	}

	if err := n.openForLogin(); err != nil {
		return err
	}

	idMgr := identity.NewProtectedIdentity(profileStore{n})
	// Load wipes what it is given, and the move to the root file needs the password once more
	again := append([]byte(nil), appPassword...)
	defer memguard.WipeBytes(again)
	recordLeft := n.takeOverRecord(func(record []byte) ([]byte, error) { return identity.RecordKey(record, again) })
	err := idMgr.Load(appPassword)
	if err != nil {
		// release the database: the next attempt (a fresh node, with the right password) must be
		// able to open it, or one typo locks the user out until the app restarts
		n.closeProfile()
		return fmt.Errorf("invalid app password or corrupted identity: %w", err)
	}
	n.warnRecordLeft(recordLeft)
	n.moveRootToFile(func() ([]byte, error) { return idMgr.UnlockKey(again) })
	if n.Cfg.IsV2() {
		n.closeProfile()
	}

	n.identity = idMgr
	n.SetUserKey(appPassword)
	n.IsReady = true
	n.Logger.Info("Login successful")

	return nil
}

func (n *Node) SetUserKey(appPassword []byte) {
	n.userKey = memguard.NewEnclave(appPassword)
}

// VerifyPassword reports whether appPassword unlocks this logged-in node's identity. It reuses the
// already-open storage (no second database handle), so it is safe to call on a running node.
func (n *Node) VerifyPassword(appPassword []byte) error {
	if n.identity == nil {
		return errors.New("node is not logged in")
	}
	done, err := n.useProfile()
	if err != nil {
		return err
	}
	defer done()
	probe := identity.NewProtectedIdentity(profileStore{n})
	return passwordError(probe.Load(appPassword))
}

// passwordError is what a check of the password reports: a root that does not open is a wrong
// password, a root that cannot be read says why instead.
func passwordError(err error) error {
	if errors.Is(err, identity.ErrInvalidPass) {
		return ErrWrongPassword
	}
	return err
}

// VerifyProfilePassword reports whether appPassword unlocks the identity stored for cfg's profile,
// without starting the node or leaving its database open. It opens the profile database, tries to
// load the identity, then closes the database again so the caller may safely remove the profile
// directory. Use it to require the real user's password before a destructive action (such as
// deleting a profile) that the WebView could otherwise trigger with no proof the user is present.
func VerifyProfilePassword(cfg *config.AppConfig, appPassword []byte) error {
	n := NewNode(context.Background(), cfg, "verify-password")
	defer n.Cancel()
	if !n.IsRegistered() {
		return errors.New("profile is not registered")
	}
	if !n.rootFileSound() && n.hasDatabase() {
		if err := n.initDB(); err != nil {
			return err
		}
	}
	defer func() {
		if n.Storage != nil {
			n.Storage.Close()
			n.Storage = nil
		}
	}()
	idMgr := identity.NewProtectedIdentity(profileStore{n})
	return passwordError(idMgr.Load(appPassword))
}

func (n *Node) Recover(mnemonic string, mnemonicPassphrase []byte, newAppPassword []byte) error {
	if n.IsRegistered() {
		return errors.New("node is already registered on this device, please clear data or use Login")
	}

	if err := n.openForNewProfile(); err != nil {
		return err
	}

	idMgr := identity.NewProtectedIdentity(profileStore{n})

	err := idMgr.Restore([]byte(mnemonic), mnemonicPassphrase)
	if err != nil {
		return fmt.Errorf("failed to recover identity from mnemonic: %w", err)
	}

	appPassCopy := make([]byte, len(newAppPassword))
	copy(appPassCopy, newAppPassword)
	if err = idMgr.Save(appPassCopy); err != nil {
		return fmt.Errorf("failed to save recovered identity: %w", err)
	}

	if err = idMgr.Load(newAppPassword); err != nil {
		return fmt.Errorf("failed to load identity after recovery: %w", err)
	}

	n.identity = idMgr
	n.SetUserKey(newAppPassword)
	n.IsReady = true
	n.Logger.Info("Identity recovered successfully from mnemonic")

	return nil
}

// RecoverFromRoot is Recover for a device that is linked to an account (MULTIDEVICE-2B-2): the profile is made from the root of the
// key tree the main device handed over, not from a phrase, and has no phrase to show. root (64 bytes) is wiped, also on failure.
func (n *Node) RecoverFromRoot(root []byte, newAppPassword []byte) error {
	defer func() {
		for i := range root {
			root[i] = 0
		}
	}()
	if n.IsRegistered() {
		return errors.New("node is already registered on this device, please clear data or use Login")
	}
	if len(root) != 64 {
		return errors.New("the root of a key tree is 64 bytes")
	}
	if err := n.openForNewProfile(); err != nil {
		return err
	}
	idMgr := identity.NewProtectedIdentity(profileStore{n})
	if err := idMgr.RestoreRoot(append([]byte(nil), root...)); err != nil {
		return fmt.Errorf("failed to recover identity from the root: %w", err)
	}
	appPassCopy := make([]byte, len(newAppPassword))
	copy(appPassCopy, newAppPassword)
	if err := idMgr.Save(appPassCopy); err != nil {
		return fmt.Errorf("failed to save recovered identity: %w", err)
	}
	if err := idMgr.Load(newAppPassword); err != nil {
		return fmt.Errorf("failed to load identity after recovery: %w", err)
	}
	n.identity = idMgr
	n.SetUserKey(newAppPassword)
	n.IsReady = true
	n.Logger.Info("Identity recovered successfully from a linked device")
	return nil
}

func (n *Node) Start() (err error) {
	// a start that fails half way must not keep the database, sockets or goroutines it opened: the
	// caller will try again with a fresh node on the same profile
	defer func() {
		if err != nil {
			n.shutdown(false)
		}
	}()
	if !n.IsReady {
		return errors.New("node is not ready: you must call Login or Register first")
	}
	if n.NetworkOff() {
		return n.startOffline()
	}
	return startNetworkFn(n)
}

// startNetworkFn is the only entry into the v1 network stack (transport, swarm, services). It is a
// variable so a test can intercept dialling and listening as one point and prove that protocol 2
// never reaches it.
var startNetworkFn = func(n *Node) error { return n.startNetwork() }

// NetworkOff reports whether this node runs without the v1 network: protocol 2, where the v2 stack
// is not built yet. Storage, wallet, profile and settings still work.
func (n *Node) NetworkOff() bool { return n.Cfg != nil && n.Cfg.IsV2() }

// V2DataDir is <data>/v2 (AD7): the directory of the v2 store, next to the v1 profile database.
// It is only the path and its creation; the v2 store itself is a later task.
func (n *Node) V2DataDir() (string, error) {
	if n.Cfg == nil || n.Cfg.Storage.DatabasePath == "" {
		return "", errors.New("profile directory unavailable")
	}
	dir := filepath.Join(filepath.Dir(n.Cfg.Storage.DatabasePath), "v2")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// startOffline brings up what v2 may use before its own stack exists: the identity and the
// wallet. It creates no transport, dispatcher, swarm or v1 service, so it opens
// no socket and starts no goroutine that talks to the network.
func (n *Node) startOffline() error {
	n.Logger.Info("EchoFog Core is starting in v2 mode without the v1 network...", "version", config.CurrentProtocolVersion)
	if n.identity == nil {
		return errors.New("the identity is not loaded")
	}
	n.identity.SwitchAccount(0)
	activeAccount, err := n.identity.GetActiveAccount()
	if err != nil {
		return fmt.Errorf("failed to get active account: %w", err)
	}
	n.ID, _ = n.identity.GetPeerID()
	privBytes, pubBytes, _ := activeAccount.GetIdentityKey()
	lockedPriv, err := privBytes.Open()
	if err != nil {
		return fmt.Errorf("failed to open private key enclave: %w", err)
	}
	copy(n.PubKey[:], pubBytes)
	lockedPriv.Destroy()

	// deriving the wallet address is offline; its servers are contacted on the first request
	n.initTonWallet()
	if _, err := n.V2DataDir(); err != nil {
		return fmt.Errorf("v2 data directory: %w", err)
	}
	n.closeProfile()
	n.countStart()
	n.Logger.Info("Node started in v2 mode: the v1 network is off")
	return nil
}

func (n *Node) startNetwork() error {
	n.Logger.Info("EchoFog Core is starting P2P network...", "version", config.CurrentProtocolVersion)

	n.identity.SwitchAccount(0)
	activeAccount, err := n.identity.GetActiveAccount()
	if err != nil {
		return fmt.Errorf("failed to get active account: %w", err)
	}
	// messages, contacts and groups are stored encrypted from here on
	if err := n.sealStorage(activeAccount); err != nil {
		return fmt.Errorf("failed to open encrypted storage: %w", err)
	}
	if err := n.initAccess(); err != nil {
		return err
	}
	n.initPasses()
	if n.gated() {
		n.Logger.Info("ACCESS: this node is "+n.AccessMode()+": only the people with its link, its contacts and those who joined before can reach it", "joined", len(n.Access.Joined()))
	}

	n.ID, _ = n.identity.GetPeerID()
	privBytes, pubBytes, _ := activeAccount.GetIdentityKey()
	lockedPriv, err := privBytes.Open()
	if err != nil {
		return fmt.Errorf("failed to open private key enclave: %w", err)
	}
	defer lockedPriv.Destroy()

	copy(n.PubKey[:], pubBytes)

	tlsConfig, err := n.identity.GenerateTLSConfig()
	if err != nil {
		return fmt.Errorf("tls config failed: %w", err)
	}

	if err := n.applyProxy(); err != nil {
		return fmt.Errorf("network.proxy: %w", err)
	}
	n.applyAnonymity()

	n.Dispatcher = dispatcher.NewDispatcher(n.Ctx)
	n.Dispatcher.SetLogger(n.Logger)
	socketBufBytes := n.Cfg.Network.SocketBufferMB * 1024 * 1024
	cc, err := congestion.Parse(n.Cfg.Network.Congestion, n.Cfg.Network.BrutalMbps)
	if err != nil {
		n.Logger.Warn("network: bad congestion setting, using BBR", "err", err)
		cc = congestion.Config{Mode: congestion.BBR}
	}
	n.Transport, err = network.NewQUICTransportWithOptions(
		n.Cfg.Network.ListenAddr,
		tlsConfig,
		network.GetQuicConfig(),
		n.identity,
		n.Cfg.Network.ProtocolVersion,
		network.TransportOptions{
			DirectSocket:      n.Cfg.Network.DirectSocket,
			SocketBufferBytes: socketBufBytes,
			Obfs:              n.Cfg.AntiDPI.Obfs != config.ObfsOff,
			OwnID:             n.ID,
			ObfsSecret:        n.Cfg.AntiDPI.ObfsPassword,
			Congestion:        cc,
		},
	)
	if err != nil {
		return fmt.Errorf("transport initialization failed: %w", err)
	}
	n.Transport.SetLogger(n.Logger.With("component", "quic_transport"))

	// A node that exposes an explicit public listener must mimic a real site in its own datacenter,
	// or it serves a mismatched SNI/IP that DPI flags; a pure client raises no such listener. When a
	// public node set no mimicry target, try to adopt a real neighbour automatically. If that fails
	// the node still runs — QUIC/UDP needs no camouflage — but without the public TCP/WS listener,
	// and keeps looking for a neighbour to turn TCP on later (retryMimicryTarget).
	n.ensureMimicryTarget(false)
	deferredTCP, skipWS := "", false
	if err := publicListenerConfigError(n.Cfg); err != nil {
		n.Logger.Warn("ANTI-DPI: no camouflage site found, so this node runs on UDP only for now: peers whose network blocks UDP cannot reach it. It keeps looking for a neighbour site and turns TCP on when it finds one; or set anti_dpi.tls_server_name and anti_dpi.camouflage_addr (see docs/anti-dpi.md)", "reason", err)
		if l := n.Cfg.Network.TCPListenAddr; l != "" && l != "off" && !loopbackListen(l) {
			deferredTCP = l
		}
		skipWS = n.Cfg.Network.WSListenAddr != "" && !loopbackListen(n.Cfg.Network.WSListenAddr)
	}

	var tcp *network.TCPTransport
	camoCert := n.tcpCamouflageCert()
	if camoCert != nil && n.Cfg.AntiDPI.TLSServerName != "" && n.Cfg.AntiDPI.CamouflageAddr != "" {
		n.Transport.SetCamouflage(*camoCert, n.Cfg.AntiDPI.TLSServerName, n.Cfg.AntiDPI.CamouflageAddr)
	}
	if n.Cfg.Network.TCPListenAddr != "off" {
		// A real certificate for your own domain makes an active prober see a genuine HTTPS site;
		// without one the node falls back to the self-signed identity certificate (probe-weak).
		stealth := n.Cfg.AntiDPI.StealthPassword
		if stealth == "" {
			stealth = n.Cfg.AntiDPI.ObfsPassword
		}
		mcfg := network.MimicryConfigFrom(network.MimicryOptions{
			StealthPassword: stealth,
			ServerName:      n.Cfg.AntiDPI.TLSServerName,
			CamouflageAddr:  n.Cfg.AntiDPI.CamouflageAddr,
		})
		if camoCert != nil {
			tcp = network.NewTCPTransport(*camoCert, mcfg,
				network.NewDefaultPeerAuthenticator(n.identity, n.Cfg.Network.ProtocolVersion, 5*time.Second))
			if n.Cfg.AntiDPI.Obfs != config.ObfsOff {
				tcp.SetNodeKeys(stealth, n.ID)
			}
			tcp.SetLogger(n.Logger.With("component", "tcp_transport"))
			if n.Cfg.AntiDPI.TLSCertFile == "" {
				n.Logger.Warn("TCP fallback uses a self-signed certificate; set anti_dpi.tls_cert_file for a real one to resist active probing")
			}
		}
	}
	tcpListen := n.Cfg.Network.TCPListenAddr
	if tcpListen == "off" || deferredTCP != "" {
		tcpListen = "" // dial out over TCP, accept on it only once a camouflage site is known
	}
	n.Net = network.NewFallbackTransport(n.Transport, tcp, n.Cfg.Network.Transport, tcpListen)
	n.Net.SetLogger(n.Logger.With("component", "transport"))
	if n.Cfg.Storage.DatabasePath != "" {
		// Remember which transport won per local network across restarts, so a censored network
		// does not re-pay the QUIC-stall learning cost every launch. Lives in the node data dir.
		n.Net.SetEnvMemoryPath(filepath.Join(n.Cfg.Storage.DatabasePath, "transport-memory.json"))
	}
	n.Net.SetTCPRemotePort(n.Cfg.Network.TCPRemotePort)
	n.applyTCPRotate()
	if n.Cfg.Network.AdvertisePort > 0 {
		n.Net.SetAdvertisedPort(n.Cfg.Network.AdvertisePort)
	}
	n.Net.SetCaps(n.announcedCaps())

	n.Swarm = swarm.NewSwarm(n.Ctx, n.Net, n.ID, n.Dispatcher, n.identity, n.Net.ConnChan(), n.Storage, n.Cfg)
	n.Swarm.SetLogger(n.Logger)
	n.Swarm.SetOnlyPinnedGuards(n.AnonMode() == config.AnonRelay)
	n.Swarm.SetPadsTunnels(n.announcedCaps().Has(handshake.CapTunnelPadding))
	n.seedTunnelPadding()
	if sni := n.announcedSNI(); sni != "" {
		n.Swarm.SetAnnouncedSNI(sni)
	}
	n.BWProbe = bwprobe.NewForSwarm(n.Swarm)
	if l := bwprobe.DefaultLimits(); n.Cfg.Network.NoBWProbeServe || n.Cfg.Network.BWProbeMBPerMin > 0 {
		l.Serve = !n.Cfg.Network.NoBWProbeServe
		if mb := n.Cfg.Network.BWProbeMBPerMin; mb > 0 {
			l.BytesPerMinute = int64(mb) << 20
		}
		n.BWProbe.SetLimits(l)
	}
	n.ExitService = exit_gateway.NewExitService()
	n.ExitService.SetSelfIPs(n.publicIPs)
	n.ExitService.SetLimits(exit_gateway.LimitsFromConfig(n.Cfg.Exit))
	if err := n.ExitService.SetDNS(n.Cfg.Exit.DNS, !n.Cfg.Exit.DNSNoFallback); err != nil {
		n.Logger.Warn("exit DNS: using the default servers", "err", err)
		_ = n.ExitService.SetDNS(nil, !n.Cfg.Exit.DNSNoFallback)
	}
	if n.Cfg.Storage.DatabasePath != "" {
		n.ExitService.SetFreeBudgetFile(filepath.Join(filepath.Dir(n.Cfg.Storage.DatabasePath), "exit-free-budget.json"))
	}
	exit_gateway.AttachToSwarm(n.Swarm, n.ExitService)
	// a download speed burst only for a client this exit serves and that tunnelled through it lately
	n.BWProbe.SetGate(n.ExitService.ProbeClient)

	// WebSocket transport: lets this node sit behind a CDN (when ws_listen_addr is set) and lets
	// it dial ws:// / wss:// peers either way
	if ws := n.buildWSTransport(); ws != nil {
		n.WS = ws
		n.Swarm.SetWSTransport(ws)
		if n.Cfg.Network.WSListenAddr != "" && skipWS {
			n.Logger.Warn("ANTI-DPI: the public WebSocket listener stays off until a camouflage site is configured", "addr", n.Cfg.Network.WSListenAddr)
		} else if n.Cfg.Network.WSListenAddr != "" {
			if err := ws.Listen(n.Cfg.Network.WSListenAddr); err != nil {
				n.Logger.Error("WebSocket listener failed", "addr", n.Cfg.Network.WSListenAddr, "err", err)
			} else {
				n.Logger.Info("WebSocket endpoint listening", "addr", n.Cfg.Network.WSListenAddr, "path", wsPath(n.Cfg))
			}
		}
	}

	// a server node checks once that its ServerHello matches the site it mimics, so an operator
	// learns if the chosen SNI gives it away; clients (no fallback listener configured) skip it
	tcpListening := tcpListen != ""
	if (n.Cfg.Network.WSListenAddr != "" && !skipWS) || tcpListening {
		go n.checkCamouflageConformance()
	}
	if deferredTCP != "" && tcp != nil {
		go n.retryMimicryTarget(deferredTCP, mimicryRetryEvery)
	}

	gsp := gossip.NewManager(n.Swarm)

	userKey, err := n.userKey.Open()
	if err != nil {
		return fmt.Errorf("failed to open user encryption key: %w", err)
	}
	defer userKey.Destroy()

	n.initTonWallet()

	server := n.Cfg.IsServer()
	if server {
		// a relay or exit holds no chats: frames for the services it does not run cost a map
		// lookup, before any signature check, decryption or disk write
		n.Swarm.DropFrameTypes(serverDroppedTypes...)
		n.Logger.Info("ROLE: server: chat, calls, file transfer and pre-key bundles are off; relay, mailboxes for others, DHT, signaling and exit run")
	}

	n.applyAccess()
	go n.sweepPasses()

	n.Discovery = discovery.NewDiscoveryService(n.Storage, gsp, n.Swarm, n.PubKey)

	if !server {
		x3dhInit, err := crypto.NewX3DHInitializer(activeAccount, n.Storage, userKey.Bytes())
		if err != nil {
			return fmt.Errorf("failed to initialize X3DH stack: %w", err)
		}
		n.crypto = crypto.NewCryptoEngine(n.ID, activeAccount, x3dhInit.GetEngine(), x3dhInit.GetSessionManager(), n.Swarm, n.Logger)

		n.Contact = contacts.NewContactService(n.Storage, n.Swarm)

		n.Messenger = messenger.NewMessageBroker(n.crypto, n.Swarm, gsp, n.identity, n.Storage.(storage.MessageStorage), n.Contact, n.Logger)
		n.Swarm.AddObserver(n.Messenger) // sends queued messages when their recipient connects
		n.Messenger.SetFilter(n.messageVerdict)
		n.Messenger.StartOutbox(n.Ctx)
		n.hookMu.Lock()
		hooks := n.messengerHooks
		n.messengerHooks = nil
		n.hookMu.Unlock()
		for _, h := range hooks {
			h()
		}
	}

	routingTable := dht.NewRoutingTable(n.PubKey, n.Storage, n.Swarm)
	n.routingTable = routingTable
	dhtEngine := dht.NewEchoFogDHT(routingTable, n.Swarm)

	go n.Dispatcher.Start()
	if err = n.Net.ListenEarly(n.Ctx); err != nil {
		return fmt.Errorf("transport listen failed: %w", err)
	}

	// the port mDNS announces to the local network is the one QUIC actually bound
	actualPort := n.Transport.UDPPort()

	myID, _ := n.identity.GetPeerID()
	n.MDNS = discovery.NewMDNS(myID, actualPort, n.Swarm)

	n.DhtEngine = dhtEngine
	n.initVPNMarket()
	n.MailboxManager = messenger.NewMailboxManager(n.Storage)
	n.RelayServer = routing.NewRelayServer(n.Swarm, n.MailboxManager, n.Logger)
	n.RelayClient = routing.NewRelayClient(n.Swarm, dhtEngine, n.Logger)
	n.RelayServer.SetPolicy(n.Cfg.Relay.Server)
	n.RelayClient.SetPolicy(n.Cfg.Relay.Client)
	if !server {
		// route messages through a configured private relay even though it does not advertise itself
		n.Messenger.SetRelaySelector(n.RelayClient.IsPreferred)
		n.Messenger.SetRelayFullCheck(n.RelayClient.IsFull)
		n.RelayClient.OnRelayAck(func(relay types.PeerID, reqID []byte, status, _ byte) {
			answer := messenger.RelayRefused
			switch status {
			case routing.RelayAckStored:
				answer = messenger.RelayStored
			case routing.RelayAckForwarded:
				answer = messenger.RelayForwarded
			}
			n.Messenger.HandleRelayAck(relay, reqID, answer)
		})
	}
	if !n.isolated() {
		n.dialConfiguredRelays()
	}
	if !server {
		if err := n.startFiles(); err != nil {
			return fmt.Errorf("file transfers: %w", err)
		}
	}

	// Publish node's own PreKeyBundle locally and to DHT for asynchronous E2EE initiation, and keep
	// it there: the first publication happens before anybody is connected, so it is repeated. A
	// server publishes none: nobody can open a chat with it.
	n.Swarm.SetBundleFetcher(dhtEngine.Get)
	if !n.isolated() && !server {
		go n.publishBundleLoop(dhtEngine)
	}

	n.Services = services.NewServiceManager(n.Logger.With("component", "services"))

	routedServices := []services.Service{n.Discovery}
	if !server {
		routedServices = append(routedServices, n.Messenger)
	}
	routedServices = append(routedServices, dhtEngine, n.RelayServer)
	for _, s := range routedServices {
		if err := n.Services.RegisterRouted(s, n.Dispatcher); err != nil {
			return fmt.Errorf("failed to register routed service %s: %w", s.Name(), err)
		}
	}

	if n.Contact != nil {
		_ = n.Services.Register(n.Contact)
	}

	if !server {
		n.CallManager = call.NewCallManager(newSwarmCallTransport(n), n.Swarm, n.ID)
		n.CallManager.SetPeerConnector(n.connectForCall)
		if n.RelayClient != nil {
			// peers no hole punch reaches (a symmetric NAT) take part through relay circuits
			cm := n.CallManager
			n.RelayClient.AddDataListener(func(_ uint32, t net_types.MessageType, payload []byte, remote types.PeerID) {
				if kind, ok := callKindOf(t); ok {
					cm.HandleRelayedFrame(kind, payload, remote)
				}
			})
		}
		_ = n.Services.Register(n.CallManager)
		// a message to somebody we are not connected to opens the connection (DHT, hole punch,
		// relay); if the peer is away, the way to the relays that keep its mail
		n.Messenger.SetConnector(func(peer types.PeerID) {
			ctx, cancel := context.WithTimeout(n.Ctx, 25*time.Second)
			defer cancel()
			if n.EnsureConnected(ctx, peer) != nil {
				n.reachMailboxes(ctx, peer)
			}
		})
		n.Messenger.SetMailboxResolver(n.Swarm.MailboxPeers)
		if !n.isolated() {
			go n.mailboxLoop()
		}
	}

	if err := n.Services.StartAll(n.Ctx); err != nil {
		return fmt.Errorf("services startup failed: %w", err)
	}

	boot := n.BootstrapNodes()
	if n.isolated() {
		boot = nil // an isolated node joins no network: the people it invited come to it
	}
	n.Swarm.SetBootstrapNodes(boot)
	if len(boot) > 0 {
		n.Swarm.ConnectBootstrap(boot)
	}

	n.Scheduler = scheduler.New(n.Ctx, n.Logger.With("component", "scheduler"))
	if n.EventBus != nil {
		n.Swarm.SetEmitter(n.EventBus)
		if n.CallManager != nil {
			n.CallManager.SetEmitter(n.EventBus)
		}
		n.DhtEngine.SetEmitter(n.EventBus)
	}

	// a node short of peers (it started offline, its network was cut, its peers left) dials the
	// bootstrap nodes, the peers it knows and the DHT's, backing off while that does not help
	_ = n.Scheduler.Schedule("swarm:maintain", 5*time.Second, func(ctx context.Context) error {
		if n.isolated() {
			return nil
		}
		if dialed := n.Swarm.MaintainPeers(); dialed > 0 {
			n.Logger.Info("Swarm: short of peers, dialing bootstrap nodes and known peers", "peers", len(n.Swarm.GetAllPeers()), "dialing", dialed)
		}
		return nil
	})
	if ps := n.Swarm.GetPeerStore(); ps != nil {
		ps.Prune(time.Now())
		_ = n.Scheduler.Schedule("peerstore:prune", time.Hour, func(ctx context.Context) error {
			ps.Prune(time.Now())
			return nil
		})
	}

	// peers connected only to signaling nodes have nobody to relay their traffic: find a relay
	if !n.isolated() {
		_ = n.Scheduler.Schedule("swarm:relay_peer", 20*time.Second, func(ctx context.Context) error {
			n.keepRelayPeer()
			return nil
		})
	}

	// Periodic Swarm inactive sessions prune (prevents zombie session heap leaks)
	if n.Swarm != nil {
		_ = n.Scheduler.Schedule("swarm:sessions_prune", 10*time.Minute, func(ctx context.Context) error {
			n.Swarm.PruneInactiveSessions(15 * time.Minute)
			return nil
		})
	}

	// expired offline messages stop taking disk and quota, and old recipients are forgotten
	if n.MailboxManager != nil {
		_ = n.Scheduler.Schedule("mailbox:cleanup", messenger.CleanupInterval, func(ctx context.Context) error {
			if n.RelayServer != nil {
				n.RelayServer.RefreshSeen() // recipients connected for days keep their mailboxes
			}
			_, err := n.MailboxManager.CleanupExpired()
			return err
		})
	}

	// Periodic DHT cache cleanup and quotas reset
	if n.DhtEngine != nil {
		_ = n.Scheduler.Schedule("dht:cache_prune", 15*time.Minute, func(ctx context.Context) error {
			n.DhtEngine.PruneExpired()
			return nil
		})
		_ = n.Scheduler.Schedule("dht:quotas_reset", 1*time.Hour, func(ctx context.Context) error {
			n.DhtEngine.ResetQuotas()
			return nil
		})
	}

	n.startNAT()

	n.Logger.Info("Node P2P network started successfully", "listen_addr", n.Transport.Addr().String())
	return nil
}

// SetBootstrapNodes replaces the nodes this node joins the network through; a running node's
// maintainer uses the new list from its next round.
func (n *Node) SetBootstrapNodes(list []string) {
	n.bootMu.Lock()
	n.Cfg.Network.BootstrapNodes = append([]string(nil), list...)
	n.bootMu.Unlock()
	if n.Swarm != nil {
		n.Swarm.SetBootstrapNodes(list)
	}
}

// BootstrapNodes returns a copy of the configured bootstrap list.
func (n *Node) BootstrapNodes() []string {
	n.bootMu.Lock()
	defer n.bootMu.Unlock()
	return append([]string(nil), n.Cfg.Network.BootstrapNodes...)
}

// publishBundleLoop puts the node's key bundle in the DHT, soon after start-up (when the first
// connections exist) and then regularly, so that anybody can start an encrypted chat with it
// without a direct connection.
func (n *Node) publishBundleLoop(engine *dht.EchoFogDHT) {
	delays := []time.Duration{2 * time.Second, 10 * time.Second, 40 * time.Second}
	for i := 0; ; i++ {
		pause := jitter.Around(10*time.Minute, jitter.Default) // no fixed DHT store clock
		if i < len(delays) {
			pause = delays[i]
		}
		select {
		case <-n.Ctx.Done():
			return
		case <-time.After(pause):
		case <-n.bundleNow:
		}
		bundle, err := n.Swarm.CreateMyPreKeyBundle()
		if err != nil {
			continue
		}
		_ = engine.Set(swarm.BundleKey(n.ID), bundle)
	}
}

// EnsureConnected connects to a peer by its ID: the DHT gives its address, a plain dial is tried,
// and when both sides are behind NATs a hole punch coordinated through a relay.
func (n *Node) EnsureConnected(ctx context.Context, peer types.PeerID) error {
	if n.Swarm.GetPeer(peer) != nil {
		return nil
	}
	// the peer may be unreachable by a plain dial (behind a NAT); that is not fatal, a hole punch
	// through a relay can still connect us, so a missing DHT address is not an error here
	addr, _ := n.DhtEngine.FindPeer(ctx, peer)
	return n.connectToPeer(ctx, peer, addr)
}

func (n *Node) Stop() { n.shutdown(true) }

// StopKeepingLog is Stop for a caller that has more to write about it; it closes the log itself (logging.Close).
func (n *Node) StopKeepingLog() { n.shutdown(false) }

// shutdown stops everything the node started. closeLog also releases the shared log file; a failed
// start keeps it, since the app goes on logging.
func (n *Node) shutdown(closeLog bool) {
	n.stopOnce.Do(func() {
		// 1. Cancel root context to signal all background loops
		if n.Cancel != nil {
			n.Cancel()
		}
		// 2. Stop node-wide scheduled tasks and wait for task completion
		if n.Scheduler != nil {
			n.Scheduler.Stop()
		}
		// 3. Gracefully stop all services in reverse DAG order
		if n.Services != nil {
			_ = n.Services.StopAll()
		}
		if n.Files != nil {
			n.Files.Stop() // downloads keep their progress for the next start
		}
		// 4. Close Swarm connections, streams, and wait for all swarm goroutines
		if n.Swarm != nil {
			n.Swarm.Close()
		}
		if n.ExitService != nil {
			n.ExitService.FlushFreeBudget() // streams are closed: what they gave away is counted
		}
		if n.passesDirty.Load() {
			_ = n.savePasses() // the traffic counted since the last save
		}
		// 5. Stop Dispatcher and drain its worker queues
		if n.Dispatcher != nil {
			n.Dispatcher.Stop()
		}
		// 6. Close transport network sockets
		n.closeExitLedger()
		if n.WS != nil {
			_ = n.WS.Close()
		}
		if n.Net != nil {
			n.Net.Close()
		} else if n.Transport != nil {
			n.Transport.Close()
		}
		// 7. FINALLY close BadgerDB when no background goroutine can access it
		if !n.awaitProfile() {
			n.Logger.Warn("stopping while an operation still has the profile database open")
		}
		if n.Storage != nil {
			n.Storage.Close()
		}
		n.Logger.Info("Node stopped cleanly")
		if closeLog {
			logging.Close() // flush and release the log file
		}
	})
}

// serverDroppedTypes are the inbound frame and stream types a server-role node discards on
// arrival: direct chat (and group) messages, call signaling and media, file transfer, and requests
// for its pre-key bundle. RelayMessageRequest is not among them: it carries mail for others.
var serverDroppedTypes = []net_types.MessageType{
	net_types.TypeChatMessage,
	net_types.TypeCallSignaling,
	net_types.TypeCallSignalingLossy,
	net_types.TypeCallMediaAudio,
	net_types.TypeCallMediaVideo,
	net_types.TypeFileXfer,
	net_types.TypeLocalPublicKeyBundleRequest,
}

// Role is the node's role: config.RoleServer or config.RoleClient.
func (n *Node) Role() string {
	if n.Cfg.IsServer() {
		return config.RoleServer
	}
	return config.RoleClient
}

func (n *Node) SendMessage(targetID types.PeerID, text string) error {
	if n.Messenger == nil {
		return errors.New("messenger not initialized")
	}
	return n.Messenger.SendChatMessage(targetID, text)
}

func (n *Node) GetMailbox() *messenger.MailboxManager {
	return n.MailboxManager
}

func (n *Node) GetMessenger() *messenger.MessageBroker {
	return n.Messenger
}

// seedTunnelPadding gives this node padding ranges of its own (exit_gateway.SetPadSeed). The seed
// is a signature over a fixed label: Ed25519 signs deterministically, so it is the same after
// every restart, and nobody without the identity key can compute it.
func (n *Node) seedTunnelPadding() {
	sig, err := n.identity.SignData([]byte("echofog/tunnel-pad-seed/v1"))
	if err != nil {
		return // the shared default ranges stay
	}
	seed := sha256.Sum256(sig)
	exit_gateway.SetPadSeed(seed[:])
}

// announcedCaps is what the node tells peers it offers: always the DHT; a relay, or only help
// with hole punching (signaling), or neither.
func (n *Node) announcedCaps() handshake.Capability {
	if n.gated() {
		// a hidden node is nobody's relay or DHT server, and peers keep its address to themselves;
		// its tunnels are padded all the same (a hidden exit is the recommended setup)
		caps := handshake.CapUnlisted
		if n.Cfg.AntiDPI.TunnelPadding {
			caps |= handshake.CapTunnelPadding
		}
		return caps
	}
	caps := handshake.CapDHTServer | handshake.CapCircuitMedia
	if n.AnonMode() != "" {
		caps |= handshake.CapUnlisted // the relay it goes in through does not pass its address on
	}
	if n.Cfg.IsServer() {
		caps |= handshake.CapServer
	}
	if n.Cfg.AntiDPI.TunnelPadding {
		// announce the TLS-in-TLS padding so peers may pad their exit tunnels to us (and we strip
		// it)
		caps |= handshake.CapTunnelPadding
	}
	switch rs := n.Cfg.Relay.Server; {
	case rs.Enabled && rs.SignalingOnly:
		caps |= handshake.CapSignal
	case rs.Enabled && rs.Private:
		// a private relay is not advertised: strangers must not pick it. The people it allows
		// reach it by its address (relay.client.relays), which bypasses this advert.
	case rs.Enabled:
		caps |= handshake.CapRelay
	}
	return caps
}

// dialConfiguredRelays connects to the relays named in relay.client.relays, so the node can use a
// private relay it was given access to (by its "host:port/<peer id>" address).
func (n *Node) dialConfiguredRelays() {
	for _, addr := range n.Cfg.Relay.Client.Relays {
		a, id, ok := network.SplitPeerAddr(addr)
		if !ok {
			n.Logger.Warn("relay address needs a peer id (host:port/<peer id>)", "addr", addr)
			continue
		}
		n.Swarm.AddPotentialPeer(id, resolveRelayHost(a))
	}
}

// resolveRelayHost resolves the host of a relay address, like the bootstrap path does, so a domain
// name works. A ws:// URL or an unresolvable value is passed through unchanged.
func resolveRelayHost(addr string) string {
	if strings.HasPrefix(addr, "ws://") || strings.HasPrefix(addr, "wss://") {
		return addr
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if ips, err := net.LookupHost(host); err == nil && len(ips) > 0 {
		return net.JoinHostPort(ips[0], port)
	}
	return addr
}

func (n *Node) GetRelayServer() *routing.RelayServer {
	return n.RelayServer
}

func (n *Node) GetRelayClient() *routing.RelayClient {
	return n.RelayClient
}

func (n *Node) GetSelfPeerID() types.PeerID {
	if n.Swarm != nil {
		return n.Swarm.GetSelfID()
	}
	if n.identity != nil {
		id, _ := n.identity.GetPeerID()
		return id
	}
	return types.PeerID{}
}

// buildWSTransport makes the optional WebSocket transport, reusing the same camouflage certificate,
// mimicry config and per-node stealth key as the TCP fallback. It is created even without a
// listener so the node can dial ws:// peers; Listen is called separately when ws_listen_addr is set.
func (n *Node) buildWSTransport() *network.WSTransport {
	cert := n.tcpCamouflageCert()
	if cert == nil {
		return nil
	}
	stealth := n.Cfg.AntiDPI.StealthPassword
	if stealth == "" {
		stealth = n.Cfg.AntiDPI.ObfsPassword
	}
	mcfg := network.MimicryConfigFrom(network.MimicryOptions{
		StealthPassword: stealth,
		ServerName:      n.Cfg.AntiDPI.TLSServerName,
		CamouflageAddr:  n.Cfg.AntiDPI.CamouflageAddr,
	})
	ws := network.NewWSTransport(*cert, mcfg,
		network.NewDefaultPeerAuthenticator(n.identity, n.Cfg.Network.ProtocolVersion, 5*time.Second), wsPath(n.Cfg))
	if n.Cfg.AntiDPI.Obfs != config.ObfsOff {
		ws.SetNodeKeys(stealth, n.ID)
	}
	ws.SetCaps(n.announcedCaps())
	ws.SetLogger(n.Logger.With("component", "ws_transport"))
	return ws
}

func wsPath(cfg *config.AppConfig) string {
	if cfg.Network.WSPath != "" {
		return cfg.Network.WSPath
	}
	return "/echofog"
}

// checkCamouflageConformance probes the mimicked site once and logs whether our ServerHello
// matches its passive fingerprint (TLS version, cipher, key_share group).
func (n *Node) checkCamouflageConformance() {
	cert := n.tcpCamouflageCert()
	if cert == nil {
		return
	}
	serverName := n.Cfg.AntiDPI.TLSServerName
	if serverName == "" {
		serverName = "www.microsoft.com"
	}
	dest := n.Cfg.AntiDPI.CamouflageAddr
	if dest == "" {
		dest = net.JoinHostPort(serverName, "443")
	}
	ctx, cancel := context.WithTimeout(n.Ctx, 20*time.Second)
	defer cancel()
	verdict, ok := mimicry.CheckServerHelloConformance(ctx, mimicry.BuildServerTLSConfig(*cert), dest, serverName)
	if ok {
		n.Logger.Info("Camouflage check: " + verdict)
	} else {
		n.Logger.Warn("Camouflage check: " + verdict)
	}
}
