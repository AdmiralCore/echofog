package mailbox

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// Errors of the queue protocol. Status-level outcomes travel in DEPOSITED and do not use them.
var (
	ErrUnknownQueue = errors.New("mailbox: unknown or expired queue")
	ErrQueueExists  = errors.New("mailbox: queue already exists")
	ErrBadRequest   = errors.New("mailbox: bad request")
	ErrRefused      = errors.New("mailbox: refused by policy")
	ErrCorrupt      = errors.New("mailbox: damaged queue record")
)

// Limits are the mailbox relay's local limits. A zero field takes the value of DefaultLimits;
// a caller that needs another value sets that field.
type Limits struct {
	// Per private queue (services.md §5.4).
	PrivateItems int
	PrivateBytes int64
	// Per public queue (services.md §5.2: separate from private queues).
	PublicItems int
	PublicBytes int64
	// Whole relay. Private and public deposits have separate counters, so a flood of first
	// contacts cannot exhaust the budget of contacts' mail.
	TotalItems int
	TotalBytes int64
	// ItemMax is the largest blob in one DEPOSIT (services.md §5).
	ItemMax int
	// QueuesPerNode bounds empty queue records one node may keep at once. The spec has per-queue
	// and total item limits but no queue-count limit; without this an authenticated peer could
	// fill the store with small records.
	QueuesPerNode int
	// Daily quota of the node that hands deposits to this relay (F) and of its diversity unit
	// (services.md §5.4). The unit's quota is QuotaFactor times the node's.
	QuotaItemsPerDay int
	QuotaBytesPerDay int64
	QuotaFactor      int
	// TrafficBytesPerDay caps the mail the relay takes and gives in one day; 0 is no cap. Above
	// it nothing new is taken; mail it holds is still given out.
	TrafficBytesPerDay int64
	// DedupeItems bounds the memories of direct DEPOSITs into public queues (p/) across the whole
	// relay. They outlive the acknowledged item by design, so they are not part of TotalItems and
	// need their own cap; the oldest are evicted first when it is reached.
	DedupeItems int
	// Lifetimes.
	QueueTTL  time.Duration // at most 30 days (services.md §5.2)
	ItemTTL   time.Duration // unacknowledged items live 7 days (services.md §5.3)
	DedupeTTL time.Duration // SHA-256(sealed) memory (services.md §5.3)
	// One FETCH long-poll (services.md §5.3) and its page.
	FetchWait  time.Duration
	FetchItems int
	// MaxWaiters bounds the long-polls parked on the relay, MaxWaitersPerKey those on one queue.
	MaxWaiters       int
	MaxWaitersPerKey int
	// NewSessionsPerSecond bounds how fast sessions the relay has not seen start to read or create
	// queues, so that a restart of an anchor is not met by all its recipients at once.
	NewSessionsPerSecond int
}

// KnownAnchorFactor multiplies the daily quota of a forwarding relay that is a listed anchor.
const KnownAnchorFactor = 50

// AnchorLimits are the limits of an anchor: a mailbox relay that an account keeps its queues on and
// that wakes it at once. Items stay 14 days, and what a forwarding replay is remembered as long.
func AnchorLimits() Limits {
	l := DefaultLimits()
	l.PrivateItems, l.PrivateBytes = 2000, 20<<20
	l.QueuesPerNode = 256
	l.TotalItems, l.TotalBytes = 1_000_000, 2<<30
	// the author of a big space hands over a letter a member for each event
	l.QuotaItemsPerDay, l.QuotaBytesPerDay = 50000, 512<<20
	l.MaxWaiters = 50000
	l.NewSessionsPerSecond = 200
	l.ItemTTL, l.DedupeTTL = 14*24*time.Hour, 14*24*time.Hour
	return l
}

// DefaultLimits returns the normative limits of services.md §5.
func DefaultLimits() Limits {
	return Limits{
		PrivateItems:     500,
		PrivateBytes:     10 << 20,
		PublicItems:      100,
		PublicBytes:      2 << 20,
		TotalItems:       100000,
		TotalBytes:       100 << 20,
		DedupeItems:      100000,
		ItemMax:          MaxBlob,
		QueuesPerNode:    64,
		QuotaItemsPerDay: 5000,
		QuotaBytesPerDay: 50 << 20,
		QuotaFactor:      3,
		QueueTTL:         30 * 24 * time.Hour,
		ItemTTL:          7 * 24 * time.Hour,
		DedupeTTL:        7 * 24 * time.Hour,
		FetchWait:        MaxWait,
		FetchItems:       500,
		MaxWaiters:       MaxWaiters,
		MaxWaitersPerKey: MaxWaitersPerKey,

		NewSessionsPerSecond: 100,
	}
}

func (l Limits) withDefaults() Limits {
	d := DefaultLimits()
	for _, f := range []struct {
		dst *int
		v   int
	}{
		{&l.PrivateItems, d.PrivateItems}, {&l.PublicItems, d.PublicItems},
		{&l.TotalItems, d.TotalItems}, {&l.ItemMax, d.ItemMax},
		{&l.DedupeItems, d.DedupeItems},
		{&l.QueuesPerNode, d.QueuesPerNode},
		{&l.QuotaItemsPerDay, d.QuotaItemsPerDay}, {&l.QuotaFactor, d.QuotaFactor},
		{&l.FetchItems, d.FetchItems},
		{&l.MaxWaiters, d.MaxWaiters}, {&l.MaxWaitersPerKey, d.MaxWaitersPerKey},
		{&l.NewSessionsPerSecond, d.NewSessionsPerSecond},
	} {
		if *f.dst == 0 {
			*f.dst = f.v
		}
	}
	for _, f := range []struct {
		dst *int64
		v   int64
	}{
		{&l.PrivateBytes, d.PrivateBytes}, {&l.PublicBytes, d.PublicBytes},
		{&l.TotalBytes, d.TotalBytes}, {&l.QuotaBytesPerDay, d.QuotaBytesPerDay},
	} {
		if *f.dst == 0 {
			*f.dst = f.v
		}
	}
	for _, f := range []struct {
		dst *time.Duration
		v   time.Duration
	}{
		{&l.QueueTTL, d.QueueTTL}, {&l.ItemTTL, d.ItemTTL},
		{&l.DedupeTTL, d.DedupeTTL}, {&l.FetchWait, d.FetchWait},
	} {
		if *f.dst == 0 {
			*f.dst = f.v
		}
	}
	if l.FetchItems > MaxScanForFetch {
		l.FetchItems = MaxScanForFetch
	}
	return l
}

// MaxScanForFetch bounds one FETCH page below the store's scan ceiling.
const MaxScanForFetch = 500

// defaultFetchMax is what FETCH.max = 0 asks for: a useful page, not an empty one
// (decisions.md T7.3 fix 3). It is still capped by Limits.FetchItems.
const defaultFetchMax = 32

// fetchScanChunk bounds how many item values one store scan materialises. The page is assembled
// chunk by chunk so a 160-byte FETCH cannot read tens of MiB of blobs before the 1 MiB page
// limit applies (fix 6). The look-ahead chunk is the reserve above the page budget.
const fetchScanChunk = 8

// pruneBatch bounds one scan of the expiry index. Pruning stops at the first live entry, so the
// usual cost of a deposit is one small index record.
const pruneBatch = 128

// MaxQueueDays is the queue lifetime unit (services.md §5.2): QUEUE_CREATE.ttl is in days.
const MaxQueueDays = 30

// storeGrace is how far past its logical lifetime the store may keep a record. The store's TTL is
// only a backstop against garbage (AD19): every lifetime that matters is in the E/ index, and the
// counters never depend on the store dropping a record.
const storeGrace = 24 * time.Hour

// maxItemOverhead is the conservative encoded overhead of one Item (tags, lengths, id, timestamp).
const maxItemOverhead = 64

// Peer is the authenticated peer of the session a stream belongs to (02-architecture §3.1). The
// package does not import the node runtime.
type Peer struct {
	Node   [32]byte
	Device [32]byte
	// SID is the session id; FETCH and ACK auth is bound to it (services.md §5.2).
	SID [16]byte
	// Path is the kind of the active path: the diversity unit of a relayed peer is unknown.
	Path mux.PathKind
	// Remote is the carrier address of the active path when known.
	Remote netip.AddrPort
}

// Config assembles a mailbox relay.
type Config struct {
	// Self is the node ID used in FORWARD.relay (services.md §5.3: M recognises relay = self).
	Self [32]byte
	// HS is the node's handshake static key; forwarded deposits are sealed to it.
	HS *identity.KeyPair
	// Store is the mailbox namespace (node/modules_mailbox.go passes Host.Store(...)).
	Store store.KV
	// Now is the corrected clock; nil means time.Now.
	Now func() time.Time
	// After supplies long-poll timers; nil means time.After.
	After func(time.Duration) <-chan time.Time
	// Rand is the randomness source for item ids and the quota salt; nil means crypto/rand.
	Rand io.Reader
	// Log receives warnings; nil is silent.
	Log *slog.Logger
	// Metered is the platform flag: a metered node does not store deposits for others
	// (platforms.md §2).
	Metered bool
	// Limits override DefaultLimits field by field.
	Limits *Limits
	// SelfDevice is this relay's device ID. hints name a relay by device ID, so FORWARD.relay may be
	// the node ID (Self) or the device ID.
	SelfDevice [32]byte
	// Forwarder makes this node a forwarding relay F (services.md 5.3): a FORWARD for another relay
	// is passed on. Nil: such a FORWARD is answered relay-unreachable.
	Forwarder Forwarder
	// IsKnownAnchor says that a node is an anchor of the signed list: its quota as F is
	// KnownAnchorFactor times larger. It is called with the server locked and must not call it.
	IsKnownAnchor func(node [32]byte) bool
}

// Forwarder carries a FORWARD to the mailbox relay it names, over a session of this node.
type Forwarder interface {
	// Connected reports whether a session with the relay exists, so that no dial is needed.
	Connected(relay []byte) bool
	// Forward sends m to the relay (dialing it only with a card F verified itself or a relay_card signed
	// by the relay, never to a private or reserved address) and returns the status M answered.
	Forward(ctx context.Context, m Forward) (uint32, error)
}

// Server is the mailbox relay state. It is safe for concurrent use.
type Server struct {
	cfg Config
	lim Limits
	now func() time.Time
	aft func(time.Duration) <-chan time.Time
	rnd io.Reader
	log *slog.Logger
	hs  *identity.KeyPair

	// underflows counts deductions that would have taken a counter below zero. The counters are
	// clamped, but each one means an item was deducted without being found (AD19).
	underflows atomic.Uint64

	// draining is the end of the mail role (SetDraining).
	draining atomic.Bool

	salt [32]byte

	// mu serialises queue accounting, quota counters and the waiter set. Store I/O happens under
	// it, but for the blob of a deposit (writing.go): the rest is small and this keeps the quotas
	// exact without a second consistency mechanism.
	mu        sync.Mutex
	waiters   map[string][]*waiter
	waiterNum int

	// sessions that were admitted to read or create queues, and the tokens left for new ones
	admitted map[[16]byte]struct{}
	tokens   float64
	tokensAt time.Time

	// writing are the item keys of blobs written and not counted yet, under mu.
	writing map[string]struct{}

	// fwdBusy are the sealed bodies being deposited, under fwdMu.
	fwdMu   sync.Mutex
	fwdBusy map[string]chan struct{}

	// dials counts the new connections F made for each sender session in the last minute.
	dials map[[16]byte][]time.Time
}

// MaxWaiters bounds the goroutines parked in long-poll FETCH, so a peer cannot hold one per
// stream indefinitely. Hitting the cap returns an empty ITEMS instead of blocking. Both are the
// defaults of the limits of the same name.
const (
	MaxWaiters       = 256
	MaxWaitersPerKey = 8
)

// New validates the configuration and opens (or creates) the per-profile quota salt.
func New(cfg Config) (*Server, error) {
	switch {
	case cfg.HS == nil:
		return nil, fmt.Errorf("%w: no handshake key", ErrBadRequest)
	case cfg.Store == nil:
		return nil, fmt.Errorf("%w: no store", ErrBadRequest)
	case cfg.Self == ([32]byte{}):
		return nil, fmt.Errorf("%w: no node id", ErrBadRequest)
	}
	s := &Server{
		cfg:     cfg,
		lim:     Limits{}.withDefaults(),
		now:     cfg.Now,
		aft:     cfg.After,
		rnd:     cfg.Rand,
		log:     cfg.Log,
		hs:      cfg.HS,
		waiters: map[string][]*waiter{},
		writing: map[string]struct{}{}, fwdBusy: map[string]chan struct{}{},
		dials: map[[16]byte][]time.Time{},

		admitted: map[[16]byte]struct{}{},
	}
	if cfg.Limits != nil {
		s.lim = cfg.Limits.withDefaults()
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.aft == nil {
		s.aft = time.After
	}
	if s.rnd == nil {
		s.rnd = rand.Reader
	}
	if s.log == nil {
		s.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}

	salt, err := s.loadSalt()
	if err != nil {
		return nil, err
	}
	s.salt = salt
	if err := s.hideOwners(); err != nil {
		return nil, err
	}
	return s, nil
}

// owner is how the store names the node that made a queue.
func (s *Server) owner(node [32]byte) (h [32]byte) {
	copy(h[:], s.opaque("mailbox-owner", node[:]))
	return h
}

// queueFrom reads a queue record with its owner in the form of owner.
func (s *Server) queueFrom(raw []byte) (queueRecord, error) {
	rec, err := parseQueueRecord(raw)
	if err == nil && rec.openOwner {
		rec.Owner, rec.openOwner = s.owner(rec.Owner), false
	}
	return rec, err
}

// hideOwners rewrites the queue records that still hold their owner's node ID. A damaged record is
// left for the code that meets it.
func (s *Server) hideOwners() error {
	prefix := []byte("q/")
	var start []byte
	for {
		entries, err := s.page(prefix, start, 64)
		if err != nil {
			return fmt.Errorf("mailbox: reading queues: %w", err)
		}
		for _, e := range entries {
			start = e.Key
			if e.damaged || len(e.Value) == 0 || e.Value[0] == queueRecordVersion {
				continue
			}
			rec, err := s.queueFrom(e.Value)
			if err != nil || rec.noAuthKey() {
				continue // damaged: no key to seal, and it must not stop the start
			}
			if err := s.putQueueLocked(e.Key[len(prefix):], rec, s.now()); err != nil {
				return fmt.Errorf("mailbox: rewriting a queue: %w", err)
			}
		}
		if len(entries) < 64 {
			return nil
		}
	}
}

// Limits returns the effective limits.
func (s *Server) Limits() Limits { return s.lim }

func (s *Server) loadSalt() ([32]byte, error) {
	var salt [32]byte
	raw, err := s.cfg.Store.Get([]byte("m/salt"))
	switch {
	case err == nil:
		if len(raw) != len(salt) {
			return salt, ErrCorrupt
		}
		copy(salt[:], raw)
		return salt, nil
	case errors.Is(err, store.ErrNotFound):
		if _, err := io.ReadFull(s.rnd, salt[:]); err != nil {
			return salt, fmt.Errorf("mailbox: quota salt: %w", err)
		}
		if err := s.cfg.Store.Put([]byte("m/salt"), salt[:]); err != nil {
			return salt, err
		}
		return salt, nil
	default:
		return salt, err
	}
}

// ---- long-poll waiters ----------------------------------------------------------------------

// waiter is one parked long-poll; it waits on every queue of keys.
type waiter struct {
	ch   chan struct{} // closed by the deposit that wakes it
	keys []string
	gone bool
}

func (s *Server) addWaiter(queues ...string) (*waiter, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiterNum >= s.lim.MaxWaiters {
		return nil, false
	}
	for _, q := range queues {
		if len(s.waiters[q]) >= s.lim.MaxWaitersPerKey {
			return nil, false
		}
	}
	w := &waiter{ch: make(chan struct{}), keys: queues}
	for _, q := range queues {
		s.waiters[q] = append(s.waiters[q], w)
	}
	s.waiterNum++
	return w, true
}

func (s *Server) removeWaiter(w *waiter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removeWaiterLocked(w)
}

func (s *Server) removeWaiterLocked(w *waiter) {
	if w.gone {
		return
	}
	w.gone = true
	s.waiterNum--
	for _, q := range w.keys {
		if list := slices.DeleteFunc(s.waiters[q], func(o *waiter) bool { return o == w }); len(list) > 0 {
			s.waiters[q] = list
		} else {
			delete(s.waiters, q)
		}
	}
}

func (s *Server) notify(queue string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range slices.Clone(s.waiters[queue]) {
		s.removeWaiterLocked(w)
		close(w.ch)
	}
}

// ---- admission of new sessions ----------------------------------------------------------------

// maxAdmitted bounds the memory of admitted sessions; a full memory is started over.
const maxAdmitted = 1 << 17

// admit lets a session read or create queues. A session not seen before costs a token; tokens come
// at NewSessionsPerSecond, with two seconds' worth kept.
func (s *Server) admit(sid [16]byte) bool {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.admitted[sid]; ok {
		return true
	}
	rate := float64(s.lim.NewSessionsPerSecond)
	if s.tokensAt.IsZero() {
		s.tokens = 2 * rate
	} else if gone := now.Sub(s.tokensAt); gone > 0 {
		s.tokens = math.Min(2*rate, s.tokens+gone.Seconds()*rate)
	}
	s.tokensAt = now
	if s.tokens < 1 {
		return false
	}
	s.tokens--
	if len(s.admitted) >= maxAdmitted {
		clear(s.admitted)
	}
	s.admitted[sid] = struct{}{}
	return true
}

// PrivateItems is how many items the private queues hold (metrics and tests).
func (s *Server) PrivateItems() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.totalLocked(false)
	if err != nil {
		return -1
	}
	return int(c.Items)
}
