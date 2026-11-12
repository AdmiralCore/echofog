package node

import (
	"context"
	"log/slog"
	"sync"
	"time"

	v2node "github.com/echofog/echofog-core/internal/v2/node"
)

// v2LinkState is what the status line says about the connection. It has exactly three values:
// there is no route, the node is looking for one, or it holds N live sessions.
type v2LinkState string

const (
	v2LinkOffline    v2LinkState = "offline"
	v2LinkConnecting v2LinkState = "connecting"
	v2LinkConnected  v2LinkState = "connected"
)

// v2LinkStatus is the connection state and the failure class behind it. It never carries an
// address, a card or a list line.
type v2LinkStatus struct {
	State    v2LinkState `json:"state"`
	Reason   string      `json:"reason"`
	Sessions int         `json:"sessions"`
}

// v2NetProbe is the platform part of the network watcher: a snapshot of the interfaces and
// whether any of them is an uplink. A fingerprint is compared to the previous one; nothing about
// it reaches the log.
type v2NetProbe interface {
	Snapshot() (fingerprint string, up bool)
}

// v2KeeperConfig is the wiring of the connection keeper. Every clock, probe and dial is injected,
// so a test drives it with fake snapshots and no network.
type v2KeeperConfig struct {
	log             *slog.Logger
	now             func() time.Time
	probe           v2NetProbe
	sessions        func() int
	background      func() v2node.Background
	dialCards       func(context.Context) (joined int, class string)
	dialEntries     func(context.Context) (joined int, class string)
	networkChanged  func(context.Context) error
	interval        time.Duration
	timeout         time.Duration
	offlineInterval time.Duration
	minBackoff      time.Duration
	maxBackoff      time.Duration
	jitter          func(time.Duration) time.Duration
	// syncDial runs the dial on the caller's goroutine; production keeps it false so the network
	// watcher is never blocked by a dial.
	syncDial bool
}

// v2Keeper keeps the runtime connected: while no live sessions remain it redials the cards of the
// peer store and then the bootstrap entries, with exponential backoff and jitter. A change of the
// interface snapshot migrates live sessions through Runtime.NetworkChanged and retries at once.
const (
	v2ReasonNetwork    = "network"
	v2ReasonBackground = "background"
)

type v2Keeper struct {
	cfg v2KeeperConfig

	mu       sync.Mutex
	backoff  time.Duration
	running  bool
	attempts []time.Time
}

func newV2Keeper(cfg v2KeeperConfig) *v2Keeper { return &v2Keeper{cfg: cfg} }

func (k *v2Keeper) start(context.Context) {}

func (k *v2Keeper) stop() {}

func (k *v2Keeper) step(context.Context, time.Time) {}

func (k *v2Keeper) status() v2LinkStatus { return v2LinkStatus{} }
