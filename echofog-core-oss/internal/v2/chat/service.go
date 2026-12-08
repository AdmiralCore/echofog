package chat

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	mrand "math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	chatcrypto "github.com/echofog/echofog-core/internal/v2/chat/crypto"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
	"google.golang.org/protobuf/proto"
)

// Crypto is the key agreement and ratchet of chat/2; *chatcrypto.Crypto satisfies it.
type Crypto interface {
	Start(peer *objects.Prekeys, dl *objects.DeviceList, first []byte) ([]byte, error)
	Encrypt(device [32]byte, plain []byte) ([]byte, error)
	AcceptPersist(sender *objects.Prekeys, dl *objects.DeviceList, id, init []byte, persist chatcrypto.PersistFunc) ([]byte, error)
	DecryptPersist(device [32]byte, id, msg []byte, persist chatcrypto.PersistFunc) ([]byte, error)
	Peer(device [32]byte) ([32]byte, bool)
	OpenEnvelope(self [32]byte, env []byte) ([]byte, error)
}

// Directory finds the devices and prekeys of an account; *dht.Client satisfies it.
type Directory interface {
	Resolve(ctx context.Context, node [32]byte) (*dht.Resolved, error)
}

// Link sends a DELIVER to a device over a session and returns the DELIVERED status. An error means
// the device could not be reached (no session, timeout): the message then goes to a mailbox.
type Link interface {
	Deliver(ctx context.Context, device [32]byte, envelope []byte) (uint32, error)
}

// Mail deposits an envelope for an account that is away (mailbox/2, T7.4). Until T7.4 a fake.
type Mail interface {
	Deposit(ctx context.Context, node [32]byte, envelope []byte) error
}

// State is where an outgoing message is (H17).
type State uint8

const (
	// StateWaiting: waiting for a connection.
	StateWaiting State = iota + 1
	// StateMailbox: handed to a mailbox; not yet confirmed by the recipient.
	StateMailbox
	// StateDelivered: the recipient confirmed it.
	StateDelivered
	// StateFailed: it cannot be sent (too large).
	StateFailed
	// StateStale: no known address of the recipient takes it any more.
	StateStale
)

// Incoming is a received message.
type Incoming struct {
	ID      [16]byte
	From    [32]byte // account node ID
	Device  [32]byte
	Message *chatpb.PersonalMessageProto
	// Stored is when the letter lay down on the mailbox relay, by the relay's clock; for one that came
	// over a session, when it came. Zero: not known.
	Stored time.Time
	// Envelope is the SHA-256 of the envelope it came in; zero: not known (a letter taken up again).
	Envelope [32]byte
}

// Events receives what happens; any field may be nil.
type Events struct {
	// Message hands a received message over. An error means it was not taken for good: the letter
	// is to be seen again.
	Message func(Incoming) error
	Status  func(id [16]byte, st State)
	// Control is a knock, a reset or a read receipt (a delivery confirmation updates the status of the
	// message instead).
	Control func(from [32]byte, c *chatpb.Control)
	// Renewed says that this node started the session with an account anew, because its letters
	// stopped opening.
	Renewed func(node [32]byte)
}

// Self is the local identity.
type Self struct {
	Node      [32]byte
	Device    [32]byte
	Account   keys.AKey // akey of the account key (Inner.sender)
	DeviceKey keys.AKey // akey of the device key (Inner.device)
}

// ServiceConfig configures a Service.
type ServiceConfig struct {
	// ReceiptDelay draws how long a delivery receipt waits for others to the same account (services.md
	// 4.4); nil: 1-3 s at random. A zero delay sends it at once.
	ReceiptDelay func() time.Duration
	Self         Self
	Crypto       Crypto
	Dir          Directory
	Link         Link
	Mail         Mail
	Store        store.KV
	Now          func() time.Time
	Events       Events
	Log          *slog.Logger // the delivery journal (deliverylog.go); nil means slog.Default
	// Intro is this account's own introduction, carried by the letter that starts a session; nil or
	// a nil result: none.
	Intro func() *chatpb.Intro
	// CardHash names the version of our card in every personal message; nil or a nil result: none.
	CardHash func() []byte
	// Revoked says the account removed the device; nil: no device is refused.
	Revoked func(account, device [32]byte) bool
	// OwnDevices lists the other devices of this account (owndev.go); nil: the directory is asked.
	OwnDevices func() [][32]byte
	// OwnPeers reaches the other devices of this account by the cards they gave, never by the directory
	// (owndev.go); nil: they are looked up like anybody.
	OwnPeers OwnPeers
	// OwnCarry adds to a wire for the own devices what they need to take it; may be nil.
	OwnCarry func(*chatpb.PersonalMessageProto) *chatpb.PersonalMessageProto
	// Introducing, when set, is told of a letter whose introduction held, before it is handed over.
	Introducing func(from [32]byte, envelope []byte)
	// Addresses says where an account receives mail; nil: what it announced into MailDir. It is used
	// when Mail is a QueueMail.
	Addresses Addresses
	// Reach is asked for a newer address of an account none of whose queues takes mail; may be nil.
	Reach Reacher
	// MailDir remembers the queues contacts announce (Control.mailbox); nil ignores announcements.
	MailDir MailDirectory
	// IsContact says whether an account is a contact that is not blocked: only such a one may announce a queue
	// or ask for our address in a letter to a member. Nil: nobody is, and the journal says so.
	IsContact func(node [32]byte) bool
	// IsBlocked says whether the account is blocked: its announcement of a queue is not kept. Nil: nobody is.
	IsBlocked func(node [32]byte) bool
	// Renews says whether a session with this account may be started anew when its letters stop opening:
	// a contact that is not blocked. Nil: never.
	Renews func(node [32]byte) bool
	// NoJitter turns the +-20 % of the retry pauses off (tests, AD13).
	NoJitter bool
	// ResolveTimeout bounds one directory lookup made for an incoming envelope (ЧМ-2); zero means
	// the default of 5 s.
	ResolveTimeout time.Duration
	// MaxResolvePerMinute bounds the directory lookups caused by incoming envelopes (ЧМ-2); zero
	// means the default of 120.
	MaxResolvePerMinute int

	// Limits; zero means the default below.
	MaxOutbox        int // all outgoing items
	MaxOutboxPerPeer int // outgoing items for one account
	MaxOutboxBytes   int // plaintext and envelope bytes of all outgoing items
	MaxSeen          int // remembered incoming message IDs
	MaxSeenPerDevice int // ... of one sender device
}

// Default limits.
const (
	DefaultMaxOutbox        = 4096
	DefaultMaxOutboxPerPeer = 512
	DefaultMaxOutboxBytes   = 64 << 20
	DefaultMaxSeen          = 500_000
	DefaultMaxSeenPerDevice = 50_000
	// MaxReceiptsPerPeer bounds the queued delivery and read receipts for one account; more are dropped (the
	// recipient already has the message, a receipt only updates a status).
	MaxReceiptsPerPeer = 16
)

// maxTrackedDevices bounds the lookup-failure and pending-reset tables (one entry per peer).
const maxTrackedDevices = 1024

// maxUnauthDevices bounds the table of unauthenticated refusals (one entry per named device).
const maxUnauthDevices = 64

// ErrOutboxFull is Send with the outbox at a limit.
var ErrOutboxFull = errors.New("chat: outbox full")

// Stats are the counters of the outbox and of the remembered IDs.
type Stats struct {
	Outbox  int
	PerPeer map[[32]byte]int
	Bytes   int
	Seen    int
	Held    int // delivery receipts that still wait before they enter the outbox (receipts.go)
}

// Service is the delivery side of chat/2: outbox, receiving, deduplication and recovery.
type Service struct {
	cfg ServiceConfig

	// hidden are the IDs of the copies of a message for other devices: no status of theirs is told
	hidden sync.Map

	journal journalMemory // storm.go

	// the letters to and from the members of spaces (member.go)
	memberKeys sync.Mutex
	members    atomic.Pointer[memberSide]

	pickMu sync.Mutex     // picking what is due: one at a time, never held over the network
	places chan struct{}  // the accounts the passes work on at once (pass.go)
	spaces chan struct{}  // ... and those that get news of a space over a session (space.go)
	work   sync.WaitGroup // the workers Dispatch left running
	tails  sync.WaitGroup // what a pass did not wait for: the second way of a letter, calls (race.go)
	// hints are the anchors letters owe, by node; hinting counts the ones asked now (hinted.go).
	hints     map[[16]byte]*hintAnchor
	hinting   int
	hintingAt map[[32]byte]int  // of them, by relay
	away      map[[16]byte]bool // queues whose anchor refused and has taken nothing since
	calls     chan struct{}     // the accounts called for letters in the mailbox at once
	hedge     time.Duration     // DirectHedge, but for a test
	wake      chan struct{}     // Woken
	dirMu     sync.Mutex        // one directory lookup for a cache miss at a time
	pacer     *time.Timer       // wakes for the letters of a return (storm.go)

	mu     sync.Mutex
	wayc   chan struct{}          // closed by RetryNow: a way to an account came
	woke   map[[32]byte]time.Time // when a new address of an account last woke its letters
	ways   uint64                 // how many times a way to an account came (RetryNow); an attempt that began before one is stale
	items  map[[16]byte]*item
	held   map[[32]byte]*heldReceipt  // delivery receipts waiting to go together (receipts.go)
	talked map[[32]byte]int64         // unix seconds of the last letter with an account (talk.go)
	busy   map[[32]byte]chan struct{} // accounts a worker has; closed when it lets go
	// incoming holds the letters being taken in now; closed when the copy at work is done
	incoming map[[32]byte]chan struct{}
	replayMu sync.Mutex          // one replay of the pending letters at a time
	replayAt time.Time           // when the pending letters are looked at next
	lanes    map[[32]byte][]call // letters in the mailbox their account is being called for
	// asked is what was asked of the recovery queues of accounts (addresses.go)
	asked map[[32]byte]*asking
	// cameWithIntro are the latest letters whose introduction held (TookIntro)
	cameWithIntro [][32]byte
	// announced is the queue each contact was told of (AnnounceQueueTo)
	announced map[[32]byte][16]byte
	// inviting: when the invitations of a call stop leaving, by its ID (call.go)
	inviting map[string]time.Time
	// again marks the accounts something became due for while a worker had them (pass.go)
	again map[[32]byte]bool

	// counters (accounting.go): active outbox items, by account, receipts by account, bytes
	count    int
	perPeer  map[[32]byte]int
	dirN     int // records of contacts queued for own devices
	receipts map[[32]byte]int
	bytes    int
	// remembered incoming IDs: in all and by sender device
	seenN   int
	seenDev map[[32]byte]int
	// resolveCache answers incoming init envelopes for an account: one DHT search per contact per
	// resolveCacheTTL (ЧМ-2).
	resolveCache map[[32]byte]resolveEntry
	// resolveAt holds the incoming lookups of the current window: the incoming flow has a budget
	// (bounded amplification, ЧМ-2).
	resolveAt []time.Time
	// unauth counts refusals of envelopes whose sender is not authenticated (a sealed envelope can
	// be made by anybody). It is bounded bookkeeping only: it never starts a reset (ЧМ-1).
	unauth map[[32]byte][]failure
	desync map[[32]byte]*desync // accounts whose letters did not open (desync.go)
	// fresh marks accounts whose peer asked for a new session inside a message that opened
	// (control Reset): the next attempt with them starts a fresh PQXDH (services.md 4.4).
	fresh map[[32]byte]bool
	// lastWord is when a letter of a device last opened, resealRate what was made anew for an account (overtake.go)
	lastWord   map[[32]byte]int64
	resealRate map[[32]byte]overtakeRate
	// boxedStart: accounts whose session start was left in a mailbox, until when (call.go)
	boxedStart map[[32]byte]int64
	// the other devices of this account, as last asked for (owndev.go)
	ownAt    time.Time
	ownDevs  [][32]byte
	receiptN int
	// catch-up of spaces: how many, for each account, and their bytes (accounting.go)
	bulkN     int
	bulkPeer  map[[32]byte]int
	bulkBytes int
	seq       uint64
}

type failure struct {
	id   [16]byte
	at   time.Time
	node [32]byte // the account the envelope named
}

// resolveEntry is the remembered answer of one incoming directory lookup.
type resolveEntry struct {
	res *dht.Resolved
	err error
	at  time.Time
	// unlisted: an init came from a device the answer does not list; the answer is trusted for
	// resolveRecheck only
	unlisted bool
}

// item is one outgoing message in the outbox.
type item struct {
	returned  int64    // the Next a return of the network gave it (storm.go)
	Carry     bool     `json:"carry,omitempty"` // it carries our introduction
	Told      []byte   `json:"told,omitempty"`  // the version of our card in its envelope
	ID        [16]byte `json:"id"`
	To        [32]byte `json:"to"`
	Plain     []byte   `json:"plain,omitempty"`
	Env       []byte   `json:"env,omitempty"`
	Device    [32]byte `json:"device"`
	State     State    `json:"state"`
	Attempts  int      `json:"attempts"`
	Next      int64    `json:"next"` // unix nanoseconds
	ForceInit bool     `json:"force_init,omitempty"`
	Resealed  int      `json:"resealed,omitempty"` // how often an envelope of it was sealed anew: refused or overtaken
	Sealed    int64    `json:"sealed,omitempty"`   // when its envelope was made, unix nanoseconds
	SealSeq   uint64   `json:"seal_seq,omitempty"` // the last Seq when it was made anew (overtake.go)
	Passed    int64    `json:"passed,omitempty"`   // when a later letter was confirmed, unix nanoseconds
	Control   bool     `json:"control,omitempty"`
	// Fan-out to the devices of an account (MULTIDEVICE-4): the item of the message goes to one device;
	// for each other device a copy is made that carries the same message ID on the wire.
	Msg      [16]byte `json:"msg,omitempty"`    // the message ID of a copy (it is the ID of the item that made it)
	Pin      bool     `json:"pin,omitempty"`    // a copy: it goes to Device only and is not shown
	Fanned   bool     `json:"fanned,omitempty"` // the copies are made
	Fam      bool     `json:"fam,omitempty"`    // a device of the account has confirmed the message
	Multi    bool     `json:"multi,omitempty"`  // its account has several devices: no queue of the account
	Receipt  bool     `json:"receipt,omitempty"`
	Wire     bool     `json:"wire,omitempty"`   // the wire of another service, not a letter of a person
	Sync     bool     `json:"sync,omitempty"`   // a sync of conversations: no letter of a person either
	Created  int64    `json:"created"`          // unix seconds
	Seq      uint64   `json:"seq"`              // order of sending, so that messages made in one instant keep it
	Init     bool     `json:"init,omitempty"`   // its envelope starts the chat session with the device
	Boxed    []byte   `json:"boxed,omitempty"`  // the mark of the envelope that is in the mailbox
	Urgent   bool     `json:"urgent,omitempty"` // what a window says now (an announcement of a call): it is not held back by the pace
	Only     []byte   `json:"only,omitempty"`   // the one device of the account it is written to (a copy for an own device); zero: any
	acct     int      // bytes counted for it while it is active, 0 when it is not counted
	acctBulk bool     // counted as catch-up of a space (accounting.go)
	trying   bool     // an attempt is at work on it; tried is s.ways when it began
	tried    uint64
	way      chan struct{} // s.wayc when the attempt began: closed when a way came since
	Since    int64         `json:"since"` // when it entered StateMailbox, StateDelivered or StateFailed, unix seconds
	// where it lies in the queues of the account (addresses.go)
	Posted   int64      `json:"posted,omitempty"` // unix nanoseconds of the last deposit of the day
	Second   bool       `json:"second,omitempty"` // the second anchor has it, or the first would not take it
	Addr     []byte     `json:"addr,omitempty"`   // the mark of the queues it was written to
	Gone     [][16]byte `json:"gone,omitempty"`   // those of them the relay does not know
	Stale    bool       `json:"stale,omitempty"`  // no known address takes it
	Full     bool       `json:"full,omitempty"`   // every mailbox asked refused it
	toldFull bool       // Full was told since the start: the window of a new start knows nothing
	// Owed are the queues that should hold the letter and do not yet; OwedAt is when they are looked at next (unix
	// nanoseconds, hinted.go).
	Owed   [][16]byte `json:"owed,omitempty"`
	OwedAt int64      `json:"owed_at,omitempty"`
	Why    string     `json:"why,omitempty"` // the reason of the last failure
	// Recovery: a request for an address, for the recovery queue only.
	Recovery bool `json:"recovery,omitempty"`
	// Call: a call signal: it goes to every anchor at once and does not leave after Until, unix
	// nanoseconds (call.go).
	Call bool `json:"call,omitempty"`
	// Space: an event or a comparison of a space not yet tried over an open session (space.go).
	Space bool `json:"space,omitempty"`
	// Low: a wire that takes the room of catch-up; Dir: a record of a contact, which has room of its own
	Low bool `json:",omitempty"`
	Dir bool `json:",omitempty"`
	// News: it was queued as news of a space, and stays catch-up of one whatever way it takes.
	News bool `json:"news,omitempty"`
	// Until, unix nanoseconds, bounds a call signal and an announcement of a room; zero: unbounded.
	Until int64 `json:"until,omitempty"`
}

const (
	outPrefix  = "out:"
	seenPrefix = "seen:"

	// seenFor is how long a received message ID is remembered (AD19: the logical term; the store TTL
	// is a day more).
	seenFor = 14 * 24 * time.Hour
	// doneFor is how long a delivered message stays in the outbox so that its status can be read.
	doneFor = 7 * 24 * time.Hour
	// mailboxFor is how long a deposit is trusted: mailbox items live 7 days (services.md 5.2).
	mailboxFor   = 7 * 24 * time.Hour
	mailboxRetry = 5 * time.Minute

	failWindow = 10 * time.Minute
)

// backoff is the pause after the n-th attempt: 2 s, 5 s, 15 s, 45 s, then every minute (v1's pace).
func backoff(n int) time.Duration {
	switch n {
	case 0:
		return 2 * time.Second
	case 1:
		return 5 * time.Second
	case 2:
		return 15 * time.Second
	case 3:
		return 45 * time.Second
	}
	return time.Minute
}

// NewService builds a Service and loads the outbox from the store.
func NewService(cfg ServiceConfig) (*Service, error) {
	if cfg.Crypto == nil || cfg.Dir == nil || cfg.Link == nil || cfg.Store == nil || cfg.Now == nil {
		return nil, errors.New("chat: Crypto, Dir, Link, Store and Now are required")
	}
	s := &Service{cfg: cfg, items: map[[16]byte]*item{}, wayc: make(chan struct{}), talked: map[[32]byte]int64{}, busy: map[[32]byte]chan struct{}{}, incoming: map[[32]byte]chan struct{}{}, lanes: map[[32]byte][]call{}, asked: map[[32]byte]*asking{}, announced: map[[32]byte][16]byte{}, inviting: map[string]time.Time{}, calls: make(chan struct{}, callLanes), hedge: DirectHedge, wake: make(chan struct{}, 1), again: map[[32]byte]bool{}, places: make(chan struct{}, passWorkers), spaces: make(chan struct{}, spaceWorkers),
		perPeer: map[[32]byte]int{}, bulkPeer: map[[32]byte]int{}, receipts: map[[32]byte]int{}, seenDev: map[[32]byte]int{}, resolveCache: map[[32]byte]resolveEntry{},
		unauth: map[[32]byte][]failure{}, desync: map[[32]byte]*desync{}, fresh: map[[32]byte]bool{}, boxedStart: map[[32]byte]int64{}, lastWord: map[[32]byte]int64{}, resealRate: map[[32]byte]overtakeRate{}}
	var after []byte
	for {
		// a damaged record costs its message, not the start of the chat
		page, next, err := store.ScanReadable(cfg.Store, []byte(outPrefix), after, store.MaxScanLimit)
		if err != nil {
			return nil, err
		}
		for _, e := range page {
			var it item
			if json.Unmarshal(e.Value, &it) != nil {
				continue // a record this build cannot read is skipped, not fatal
			}
			if it.Created == 0 {
				it.Created = cfg.Now().Unix() // a record from before the lifetimes: it starts now
			}
			s.items[it.ID] = &it
			if it.Pin {
				s.hidden.Store(it.ID, true)
			}
			if it.Seq > s.seq {
				s.seq = it.Seq
			}
			if it.active() {
				s.addLocked(&it)
			}
		}
		if next == nil {
			break
		}
		after = next
	}
	if err := s.loadSeen(); err != nil {
		return nil, err
	}
	if err := s.scan(anewPrefix, func(e store.Entry) {
		if len(e.Value) == 32 {
			s.markFreshLocked([32]byte(e.Value))
		}
	}); err != nil {
		return nil, err
	}
	if err := s.scan(boxedPrefix, func(e store.Entry) {
		if len(e.Value) == 32+8 {
			s.leftBoxedLocked([32]byte(e.Value[:32]), int64(binary.BigEndian.Uint64(e.Value[32:])))
		}
	}); err != nil {
		return nil, err
	}
	s.loadTalk()
	s.loadAnnounced()
	return s, nil
}

func outKey(id [16]byte) []byte { return []byte(outPrefix + hex.EncodeToString(id[:])) }

// persist stores the item. s.mu is held.
func (s *Service) persist(it *item) error {
	raw, err := json.Marshal(it)
	if err != nil {
		return err
	}
	return s.cfg.Store.Put(outKey(it.ID), raw)
}

// Send queues a message for the account to and returns its ID. The message is stored before this
// returns, so it survives a restart. A message above the largest bucket is refused: it goes as a file.
func (s *Service) Send(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) ([16]byte, error) {
	return s.enqueue(to, m, false)
}

func (s *Service) enqueue(to [32]byte, m *chatpb.PersonalMessageProto, forceInit bool) ([16]byte, error) {
	return s.put(to, m, forceInit, false, false)
}

func (s *Service) put(to [32]byte, m *chatpb.PersonalMessageProto, forceInit, recovery, space bool) ([16]byte, error) {
	return s.putTo(to, [32]byte{}, 0, m, forceInit, recovery, space)
}

// putTo is put with a device that alone is written to (only; zero: any), and a term after which the item is let go
// (life; zero: none of its own).
func (s *Service) putTo(to, only [32]byte, life time.Duration, m *chatpb.PersonalMessageProto, forceInit, recovery, space bool, mark ...func(*item)) ([16]byte, error) {
	var id [16]byte
	if m == nil {
		return id, errors.New("chat: no message")
	}
	if _, err := rand.Read(id[:]); err != nil {
		return id, err
	}
	s.settleDeferred(to) // a request taken by now: its queue is there for this letter
	msg := proto.Clone(m).(*chatpb.PersonalMessageProto)
	msg.Id = hex.EncodeToString(id[:])
	if s.cfg.CardHash != nil {
		msg.CardHash = s.cfg.CardHash()
	}
	plain, err := chatpb.PadPersonal(msg)
	if err != nil {
		return id, err
	}
	if msg.GetControl() == nil && msg.GetMetadata() == "" {
		if err := s.introduceAhead(to, len(plain)); err != nil {
			return id, err
		}
	}
	now := s.cfg.Now()
	it := &item{ID: id, To: to, Plain: plain, State: StateWaiting, Next: now.UnixNano(), ForceInit: forceInit,
		Control: msg.GetControl() != nil, Receipt: recovery || msg.GetControl().GetDelivered() != nil || msg.GetControl().GetRead() != nil, Wire: msg.GetMetadata() != "", Sync: len(msg.GetConvSync()) > 0, Created: now.Unix(), Recovery: recovery, Space: space, News: space, Call: msg.GetCall() != nil, Carry: msg.GetControl().GetMailboxes() != nil}
	if only != ([32]byte{}) {
		it.Only = only[:]
	}
	it.Dir = len(it.Only) == 32 && strings.HasPrefix(msg.GetMetadata(), ContactWirePrefix)
	for _, f := range mark {
		f(it)
	}
	// a call and the word of a window go ahead of the pace; any other wire (a forward, an album, a voice message) is
	// counted in it like a letter
	it.Urgent = strings.HasPrefix(msg.GetMetadata(), "fogcall2:")
	if roomAnnouncement(msg.GetMetadata()) {
		it.Until = now.Add(roomLife).UnixNano()
	}
	if life > 0 {
		it.Until = now.Add(life).UnixNano()
	}
	s.mu.Lock()
	if c := msg.GetCall(); c != nil {
		it.Until = now.Add(callLife).UnixNano()
		if c.GetKind() == chatpb.CallKind_CALL_KIND_INVITE {
			it.Until = s.inviteEnd(c.GetCallId(), now).UnixNano()
		}
	}
	if !s.admitLocked(it) {
		s.mu.Unlock()
		return id, ErrOutboxFull
	}
	if err := s.persist(it); err != nil {
		s.mu.Unlock()
		return id, err
	}
	s.seq++
	it.Seq = s.seq
	s.items[id] = it
	s.addLocked(it)
	s.persistOrLog(it)
	if !it.Control && !it.Wire {
		s.talkLocked(to)
	}
	s.mu.Unlock()
	s.dlOut(it, "queued", "", "")
	s.emitStatus(id, StateWaiting)
	s.notifyAccount(to) // due now: not at the next tick
	return id, nil
}

// Status reports where an outgoing message is.
func (s *Service) Status(id [16]byte) (State, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[id]
	if !ok {
		return 0, false
	}
	return shownLocked(it), true
}

func (s *Service) emitStatus(id [16]byte, st State) {
	if _, copyOf := s.hidden.Load(id); copyOf {
		return // the copy for another device is not a message of the user
	}
	if f := s.cfg.Events.Status; f != nil {
		f(id, st)
	}
}

// RetryNow makes the items that wait for an account, in the outbox or in its mailbox (every one when
// to is nil), due at once and starts their pauses over: a way to it has appeared (a session with it, or with the entry node).
// The dial backoff of the session table still bounds how often the network is tried.
func (s *Service) RetryNow(to *[32]byte) {
	now := s.cfg.Now().UnixNano()
	s.mu.Lock()
	s.ways++
	close(s.wayc)
	s.wayc = make(chan struct{})
	var waiting []*item
	for _, it := range s.items {
		if to != nil && it.To != *to {
			continue
		}
		switch it.State {
		case StateWaiting:
			it.Attempts = 0
			waiting = append(waiting, it)
		case StateMailbox:
			// went to the mailbox for want of a way: with one now its call is not waited for
			waiting = append(waiting, it)
		}
	}
	var due [][32]byte
	if to != nil {
		// a way to one account: what waits for it goes now
		for _, it := range waiting {
			it.Next = now
			due = append(due, it.To)
		}
	} else {
		due = s.spreadLocked(waiting, now)
		s.armPaceLocked()
	}
	s.mu.Unlock()
	for _, acct := range due {
		s.notifyAccount(acct)
	}
}

type lookup struct {
	res *dht.Resolved
	err error
}

// set moves an item to a state and stores it.
func (s *Service) set(it *item, st State, next time.Time) {
	s.mu.Lock()
	if s.items[it.ID] != it || !it.active() {
		s.mu.Unlock()
		return // delivered, failed and removed are final: what comes later does not count
	}
	changed := it.State != st
	it.State = st
	if st == StateDelivered || st == StateFailed || (st == StateMailbox && changed) {
		it.Since = s.cfg.Now().Unix()
	}
	if st == StateDelivered || st == StateFailed {
		s.dropLocked(it)
		it.Plain, it.Env = nil, nil
	}
	if !next.IsZero() {
		it.Next = s.afterWayLocked(it, next.UnixNano())
	}
	s.persistOrLog(it)
	to, told, shown := it.To, it.Told, shownLocked(it)
	s.mu.Unlock()
	if st == StateDelivered && len(told) > 0 {
		_ = s.cfg.Store.Put(toldKey(to), told) // lost, the introduction goes once more
	}
	if changed {
		s.dlState(it, st)
		s.emitStatus(it.ID, shown) // a stale address outlasts a pause
	}
	if st == StateDelivered && it.Pin {
		s.familyConfirmed(it.Msg, it.To)
	}
}

// afterWayLocked is when the item is due next. An attempt that began before a way to its account
// came saw the world without it: what it ends with (a pause, the wait for a call) must not put off
// the attempt the way asked for, so the item is due at once. s.mu is held.
func (s *Service) afterWayLocked(it *item, next int64) int64 {
	if it.trying && it.tried != s.ways {
		return s.cfg.Now().UnixNano()
	}
	// a letter that may have been overtaken is looked at when its receipt has had its time (overtake.go)
	if due := it.Passed + int64(overtakeWait); it.Passed != 0 && due > s.cfg.Now().UnixNano() {
		next = min(next, due)
	}
	return next
}

// retry schedules the next attempt after the n-th one.
func (s *Service) retry(it *item, st State) {
	s.mu.Lock()
	n := it.Attempts
	it.Attempts++
	s.mu.Unlock()
	pause := backoff(n)
	s.mu.Lock()
	if n >= unknownAfter && it.Why == whyNotFound {
		pause = unknownEvery // nobody knows the account: it is looked up ever more rarely
	}
	s.mu.Unlock()
	if !s.cfg.NoJitter {
		pause = time.Duration(float64(pause) * (0.8 + 0.4*mrand.Float64())) // +-20 % (AD13)
	}
	s.dlOut(it, "retry", "", "", "attempt", n+1)
	s.set(it, st, s.cfg.Now().Add(pause))
}

// envelope makes sure the item has an envelope for a device of the answer res. false: it did not
// and the item is dealt with.
func (s *Service) envelope(it *item, res *dht.Resolved) bool {
	pk := pickPrekeysOf(res, it)
	if pk == nil {
		s.why(it, whyNotFound)
		s.dlOut(it, "not-sent", "", "no-prekeys")
		s.retry(it, s.keepState(it))
		return false
	}
	s.mu.Lock()
	needBuild := len(it.Env) == 0 || it.Device != pk.DeviceID
	if needBuild && s.fresh[it.To] {
		// an authenticated Reset asked for a new session: the first item starts it, the rest of
		// the items for the account go over the session it makes
		it.ForceInit = true
		delete(s.fresh, it.To)
	}
	s.mu.Unlock()
	if needBuild {
		env, err := s.build(it, pk, res.Devices)
		if err != nil {
			if errors.Is(err, errTooLarge) {
				s.why(it, whyTooLarge)
				s.fail(it, "too-large")
				return false
			}
			s.dlOut(it, "not-sent", "", "build")
			s.retry(it, s.keepState(it))
			return false
		}
		s.mu.Lock()
		if !it.active() {
			s.mu.Unlock()
			return false
		}
		it.Env, it.Device, it.ForceInit = env, pk.DeviceID, false
		it.Sealed = s.cfg.Now().UnixNano()
		s.resizeLocked(it)
		s.persistOrLog(it)
		if it.Init {
			_ = s.cfg.Store.Delete(anewKey(it.To)) // the new session is on its way with it
			s.forgetBoxedLocked(it.To)
		}
		s.mu.Unlock()
	}
	return true
}

func (s *Service) attempt(ctx context.Context, it *item, lookups map[[32]byte]lookup) {
	if s.spent(it) {
		return
	}
	s.mu.Lock()
	it.trying, it.tried, it.way = true, s.ways, s.wayc
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		it.trying = false
		s.mu.Unlock()
	}()
	s.attempt1(ctx, it, lookups)
}

func (s *Service) attempt1(ctx context.Context, it *item, lookups map[[32]byte]lookup) {
	lk := it.To // a copy for one device of an own account has its own lookup: the answer names that device alone
	if len(it.Only) == 32 {
		lk = [32]byte(it.Only)
	}
	s.mu.Lock()
	if s.renewLocked(it) {
		delete(lookups, lk) // looked up again, for a new start
	}
	s.mu.Unlock()
	own := len(it.Only) == 32 && s.cfg.OwnPeers != nil
	var queues []MailTarget
	l, ok := lookups[lk]
	if own {
		// no card, no way: the item rests until a card comes (RetryNow) or its term ends
		res, targets, has := s.cfg.OwnPeers.Peer([32]byte(it.Only))
		if !has {
			s.dlOut(it, "not-sent", "", "no-own-device-card")
			s.set(it, s.keepState(it), s.cfg.Now().Add(noCardPause))
			return
		}
		l, ok, queues = lookup{res: res}, true, targets
	}
	if !ok {
		s.mu.Lock()
		forced := it.ForceInit || s.fresh[it.To]
		s.mu.Unlock()
		rctx := ctx
		if forced {
			rctx = WithFreshStart(ctx) // a new Start must not take a one-time prekey that was used
		}
		if len(it.Only) == 32 {
			rctx = WithDevice(rctx, [32]byte(it.Only))
		}
		l.res, l.err = s.cfg.Dir.Resolve(rctx, it.To)
		lookups[lk] = l
	}
	res, err := l.res, l.err
	if err != nil || res == nil || res.Devices == nil {
		s.why(it, whyNotFound)
		s.dlOut(it, "not-sent", "", "no-directory-answer")
		s.retry(it, s.keepState(it))
		return
	}
	s.overtaken(it)
	if !s.envelope(it, res) {
		return
	}
	s.fanOut(it, res)
	// A received Reset (forceFresh) or a new session (invalidate) may drop the envelope concurrently:
	// read the device and the envelope under the same lock they are written with (ЧМ-6).
	s.mu.Lock()
	to, device, env := it.To, it.Device, it.Env
	boxed := s.boxedLocked(it)
	first := s.startingLocked(it)
	var firstBoxed bool
	var firstNext int64
	if first != nil {
		firstBoxed, firstNext = first.State == StateMailbox, first.Next
	}
	s.mu.Unlock()
	if own {
		s.sendToOwn(ctx, it, device, env, queues, first != nil)
		return
	}
	if it.Recovery {
		s.ask(ctx, it, to, env)
		return
	}
	if open, ok := s.cfg.Link.(OpenLink); ok && it.races() && len(it.Only) != 32 {
		switch {
		case boxed:
			// it waits in the mailbox: the call that may find the device is not waited for
			s.keepBoxed(ctx, it, to, env)
			s.callBack(ctx, it, device, env)
		case first != nil && firstBoxed:
			// the letter that starts the session is in the mailbox: this one follows it there, the
			// only way on which it cannot get there first
			if !s.deposit(ctx, to, it, env, CallAfter) {
				s.retry(it, s.keepState(it))
			}
		case first != nil:
			// the first is nowhere yet: this one waits for it
			s.set(it, s.keepState(it), time.Unix(0, max(firstNext, s.cfg.Now().Add(time.Second).UnixNano())))
		default:
			s.race(ctx, open, it, to, device, env)
		}
		return
	}
	s.dlOut(it, "sent", "direct", "call")
	status, err := s.deliver(ctx, it, device, env)
	if s.sent(it, device, env, status, err) {
		return
	}
	if len(it.Only) == 32 {
		s.retry(it, StateWaiting) // sealed for one device: no mailbox of the account could hand it to the right one
		return
	}
	// not reachable directly: a mailbox takes it once; the recipient's receipt confirms it
	s.mu.Lock()
	// The same writers (invalidate, forceFresh) may drop the envelope between the failed delivery
	// and the mailbox hand-off: read what Mail gets under s.mu (ЧМ-6).
	to, env = it.To, it.Env
	inBox := s.boxedLocked(it)
	s.mu.Unlock()
	if inBox {
		s.keepBoxed(ctx, it, to, env)
		return
	}
	if s.deposit(ctx, to, it, env, mailboxRetry) {
		return
	}
	s.retry(it, StateWaiting)
}

// report tells a directory that wants to know what a send learned.
func (s *Service) report(account, device [32]byte, r Reason) {
	if rp, ok := s.cfg.Dir.(Reporter); ok {
		rp.Report(account, device, r)
	}
}

// keepState is the state an item keeps when an attempt failed: one in a mailbox stays there.
func (s *Service) keepState(it *item) State {
	s.mu.Lock()
	defer s.mu.Unlock()
	if it.State == StateMailbox {
		return StateMailbox
	}
	return StateWaiting
}

// keepBoxed looks after a letter that lies in the mailbox: what is due of its deposits is made.
func (s *Service) keepBoxed(ctx context.Context, it *item, to [32]byte, env []byte) {
	next := s.cfg.Now().Add(mailboxRetry)
	if qm, book, ok := s.queues(); ok {
		s.post(ctx, qm, book, it, to, env)
		next = s.nextDue(it, mailboxRetry)
	}
	s.set(it, StateMailbox, next)
}

var errTooLarge = errors.New("chat: envelope above the limit")

// pickPrekeys chooses the device to send to: the first listed device whose prekeys the list vouches
// for; the other devices get copies of their own (fanout.go, services.md 4.4).
func pickPrekeys(res *dht.Resolved) *objects.Prekeys {
	for _, p := range res.Prekeys {
		if p != nil && p.VouchedBy(res.Devices) {
			return p
		}
	}
	return nil
}

// pickPrekeysOf is the choice for an item: what is meant for one device, a copy of an own account
// (Only) or of the recipient's (Pin), is sealed for that device and no other.
func pickPrekeysOf(res *dht.Resolved, it *item) *objects.Prekeys {
	switch {
	case len(it.Only) == 32:
		return pickPrekeysFor(res, it.Only)
	case it.Pin:
		return pickPrekeysFor(res, it.Device[:])
	}
	return pickPrekeys(res)
}

// wireID is the message ID its envelope carries.
func (it *item) wireID() [16]byte {
	if it.Msg != ([16]byte{}) {
		return it.Msg
	}
	return it.ID
}

// build makes the sealed envelope of an item for a device.
func (s *Service) build(it *item, pk *objects.Prekeys, dl *objects.DeviceList) ([]byte, error) {
	s.mu.Lock()
	plain, force := it.Plain, it.ForceInit
	s.mu.Unlock()
	wire := it.wireID()
	in := &chatpb.Inner{Sender: s.cfg.Self.Account, Device: s.cfg.Self.DeviceKey, Id: wire[:], Time: uint64(s.cfg.Now().Unix())}
	if !force {
		m, err := s.cfg.Crypto.Encrypt(pk.DeviceID, plain)
		switch {
		case err == nil:
			in.Ratchet = m
		case !errors.Is(err, chatcrypto.ErrNoSession):
			return nil, err
		}
	}
	if in.Ratchet == nil {
		init, err := s.cfg.Crypto.Start(pk, dl, plain)
		if err != nil {
			return nil, err
		}
		in.PqxdhInit = init
		s.report(it.To, pk.DeviceID, ReasonStarted)
	}
	raw, told, err := s.marshalInner(it.To, in, it.Carry)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	it.Told = told
	s.mu.Unlock()
	ik, err := keys.ParseKind(pk.Body.GetIk(), keys.X25519)
	if err != nil {
		return nil, err
	}
	env, err := chatcrypto.SealEnvelope(dl.NodeID, [32]byte(ik.Key()), pk.Body.GetSealKem(), raw)
	if err != nil {
		return nil, err
	}
	if len(env) > chatpb.MaxEnvelope {
		return nil, errTooLarge
	}
	s.mu.Lock()
	it.Init = len(in.PqxdhInit) > 0
	s.mu.Unlock()
	return env, nil
}

// arriving gives the caller the one place at which a copy of the letter h is worked on, after
// whoever has it lets go; done leaves it. Nil: ctx ended first. The ID is the sender's random one,
// so nobody else can make a letter wait.
func (s *Service) arriving(ctx context.Context, h [32]byte) (done func()) {
	for {
		s.mu.Lock()
		held, taken := s.incoming[h]
		if !taken {
			ch := make(chan struct{})
			s.incoming[h] = ch
			s.mu.Unlock()
			return func() {
				s.mu.Lock()
				delete(s.incoming, h)
				s.mu.Unlock()
				close(ch)
			}
		}
		s.mu.Unlock()
		select {
		case <-held:
		case <-ctx.Done():
			return nil
		}
	}
}

// dispatch hands an opened letter on. An error means the application did not take it.
func (s *Service) dispatch(node, device [32]byte, id [16]byte, pm *chatpb.PersonalMessageProto, stored int64, envelope [32]byte) error {
	s.heard(node)
	s.noteCard(context.Background(), node, pm.GetCardHash())
	if c := pm.GetControl(); c != nil {
		if c.GetMailboxes() != nil {
			return nil // the introduction it came with is read already
		}
		if c.GetAddressRequest() != nil {
			s.answerAddressRequest(node) // and the application hears of it too
		}
		if q := c.GetMailbox(); q != nil {
			// where the contact receives mail while away; the newest announcement wins, one that has
			// ended is ignored
			if s.cfg.MailDir != nil {
				var t MailTarget
				copy(t.Relay[:], q.GetRelay())
				copy(t.Queue[:], q.GetQueue())
				t.NotAfter = time.Unix(int64(q.GetNotAfter()), 0)
				t.RelayCard = q.GetRelayCard()
				// it must end in the future and within a queue's longest life (30 days)
				if now := s.cfg.Now(); now.Before(t.NotAfter) && !t.NotAfter.After(now.Add(maxQueueLife)) {
					s.announcedQueue(node, device, t)
				}
			}
			return nil
		}
		if d := c.GetDelivered(); d != nil {
			for _, raw := range d.GetIds() {
				var mid [16]byte
				copy(mid[:], raw)
				s.mu.Lock()
				it, ok := s.items[mid]
				confirmed := ok && it.To == node && it.State != StateFailed
				var seq uint64
				if confirmed && it.Device == device {
					seq = it.Seq
				}
				s.mu.Unlock()
				if confirmed {
					s.dlOut(it, "receipt", "", "")
					if it.Device != device && it.Device != ([32]byte{}) && s.hasCopies(mid) {
						s.familyConfirmed(mid, node) // another device of the account: this envelope goes on
					} else {
						s.set(it, StateDelivered, time.Time{})
					}
				}
				s.passed(node, device, seq)
				s.deviceConfirmed(mid, node, device)
			}
			return nil
		}
		if c.GetReset_() != nil {
			// It came inside a message that opened, so this device is authenticated: only such a
			// signal may start a fresh PQXDH (ЧМ-1).
			s.forceFresh(node)
		}
		if f := s.cfg.Events.Control; f != nil {
			f(node, c)
		}
		return nil
	}
	if pm.GetMetadata() == "" {
		s.mu.Lock()
		s.talkLocked(node)
		s.mu.Unlock()
	}
	if f := s.cfg.Events.Message; f != nil {
		in := Incoming{ID: id, From: node, Device: device, Message: pm, Envelope: envelope}
		if stored > 0 {
			in.Stored = time.Unix(stored, 0)
		}
		return f(in)
	}
	return nil
}

// markFreshLocked notes that the next letter to node starts the session anew. s.mu is held, or the
// service is not running yet.
func (s *Service) markFreshLocked(node [32]byte) {
	if _, known := s.fresh[node]; !known && len(s.fresh) >= maxTrackedDevices {
		// full: forget an arbitrary entry, never grow
		for k := range s.fresh {
			delete(s.fresh, k)
			break
		}
	}
	s.fresh[node] = true
}

// forceFresh asks for a new PQXDH session with node on the next attempt. It is called only for a
// control Reset that arrived inside a message that opened: the device that sent it proved it holds
// the session, so its request is trusted (services.md 4.4, ЧМ-1).
func (s *Service) forceFresh(node [32]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.markFreshLocked(node)
	for _, it := range s.items {
		if it.To == node && it.active() && len(it.Env) > 0 {
			it.Env = nil
			s.resizeLocked(it)
			s.persistOrLog(it)
		}
	}
}

const (
	// resolveCacheTTL is how long one answer serves incoming init envelopes for an account, and the
	// window of the incoming lookup budget (ЧМ-2).
	resolveCacheTTL = time.Minute
	// resolveTimeoutFallback bounds one incoming lookup when the config gives no limit.
	resolveTimeoutFallback = 5 * time.Second
	// resolveBudgetFallback bounds the incoming lookups of one window when the config gives no limit.
	resolveBudgetFallback = 120
)

// errResolveLimited says the incoming flow spent its lookup budget for this window.
var errResolveLimited = errors.New("chat: incoming directory lookups are limited")

// resolveForIncoming finds an account named by an incoming init. An answer, including a failure,
// is remembered for resolveCacheTTL, so a flood of envelopes for one contact causes at most one DHT
// search per window: the DHT must not learn, beyond that, whom the recipient is interested in. The
// lookup has a time limit of its own, and the whole incoming flow has a budget (ЧМ-2, bounded
// amplification).
func (s *Service) resolveForIncoming(ctx context.Context, node [32]byte) (*dht.Resolved, error) {
	if res, err, ok := s.cachedResolve(node); ok {
		return res, err
	}
	// One cache miss at a time: two inits for one account must not become two searches.
	s.dirMu.Lock()
	defer s.dirMu.Unlock()
	if res, err, ok := s.cachedResolve(node); ok {
		return res, err
	}
	if !s.takeResolveSlot() {
		return nil, errResolveLimited
	}
	timeout := s.cfg.ResolveTimeout
	if timeout <= 0 {
		timeout = resolveTimeoutFallback
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := s.cfg.Dir.Resolve(rctx, node)
	s.cacheResolve(node, res, err)
	return res, err
}

func (s *Service) cachedResolve(node [32]byte) (*dht.Resolved, error, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.resolveCache[node]
	if !ok || !s.cfg.Now().Before(e.at.Add(resolveCacheTTL)) {
		return nil, nil, false
	}
	if e.unlisted && !s.cfg.Now().Before(e.at.Add(resolveRecheck)) {
		return nil, nil, false
	}
	return e.res, e.err, true
}

// resolveRecheck is how long a kept answer that lacks a device an init came from is trusted.
const resolveRecheck = 2 * time.Second

// markUnlisted notes that the answer kept for an account lacks the device of an init: after a moment
// the next init looks again instead of waiting for the end of the minute.
func (s *Service) markUnlisted(node [32]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.resolveCache[node]; ok {
		e.unlisted = true
		s.resolveCache[node] = e
	}
}

func (s *Service) cacheResolve(node [32]byte, res *dht.Resolved, err error) {
	now := s.cfg.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.resolveCache[node]; !ok && len(s.resolveCache) >= maxTrackedDevices {
		for k := range s.resolveCache { // full: forget an arbitrary entry, never grow
			delete(s.resolveCache, k)
			break
		}
	}
	s.resolveCache[node] = resolveEntry{res: res, err: err, at: now}
}

// takeResolveSlot spends one lookup of the incoming flow's window.
func (s *Service) takeResolveSlot() bool {
	now := s.cfg.Now()
	limit := s.cfg.MaxResolvePerMinute
	if limit <= 0 {
		limit = resolveBudgetFallback
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.resolveAt[:0:0]
	for _, at := range s.resolveAt {
		if now.Sub(at) < resolveCacheTTL {
			kept = append(kept, at)
		}
	}
	s.resolveAt = kept
	if len(s.resolveAt) >= limit {
		return false
	}
	s.resolveAt = append(s.resolveAt, now)
	return true
}

// noteUnauthenticated records a refusal of an envelope whose sender is not authenticated. An
// envelope is sealed to the receiver by whoever makes it, so anybody with the public prekeys can
// make one that names a contact: such refusals are kept apart, bounded, and never start a Reset or
// replace a session (services.md 4.4, ЧМ-1). All named devices share one table and one budget.
func (s *Service) noteUnauthenticated(device, node [32]byte, id [16]byte) {
	now := s.cfg.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for dev, list := range s.unauth {
		kept := list[:0:0]
		for _, f := range list {
			if now.Sub(f.at) < failWindow {
				kept = append(kept, f)
			}
		}
		if len(kept) == 0 {
			delete(s.unauth, dev)
		} else {
			s.unauth[dev] = kept
		}
	}
	list := s.unauth[device]
	for _, f := range list {
		if f.id == id {
			return
		}
	}
	if _, known := s.unauth[device]; !known && len(s.unauth) >= maxUnauthDevices {
		var oldest [32]byte
		var at time.Time
		first := true
		for dev, l := range s.unauth {
			if last := l[len(l)-1].at; first || last.Before(at) {
				oldest, at, first = dev, last, false
			}
		}
		delete(s.unauth, oldest)
	}
	s.unauth[device] = append(list, failure{id: id, at: now, node: node})
}

// invalidate drops the envelopes made for an account before its session was replaced: they cannot be
// opened by the new one, so they are made again at the next attempt.
func (s *Service) invalidate(node [32]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, it := range s.items {
		if it.To == node && it.active() && len(it.Env) > 0 {
			it.Env = nil
			s.resizeLocked(it)
			s.persistOrLog(it)
		}
	}
}

// announcedKey is the one record of the queues the contacts were told of, as talkKey is of the talk.
const announcedKey = "announced"

// maxAnnounced bounds the contacts whose queue is remembered.
const maxAnnounced = 4096

// AnnounceQueueTo tells each of the contacts that was not told of the queue yet; one that was is left
// alone. A contact that came after the queue was made is told by the next call.
func (s *Service) AnnounceQueueTo(contacts [][32]byte, q mailbox.QueueRef, card []byte) {
	changed := false
	for _, c := range contacts {
		s.mu.Lock()
		told := s.announced[c] == q.Queue
		full := len(s.announced) >= maxAnnounced
		_, known := s.announced[c]
		s.mu.Unlock()
		if told || (full && !known) {
			continue
		}
		if s.AnnounceQueue(c, q, card) != nil {
			continue // the outbox is full: the next call tries again
		}
		s.mu.Lock()
		s.announced[c] = q.Queue
		s.mu.Unlock()
		changed = true
	}
	if changed {
		s.saveAnnounced()
	}
}

func (s *Service) saveAnnounced() {
	s.mu.Lock()
	kept := make(map[string]string, len(s.announced))
	for c, q := range s.announced {
		kept[hex.EncodeToString(c[:])] = hex.EncodeToString(q[:])
	}
	s.mu.Unlock()
	if raw, err := json.Marshal(kept); err == nil {
		_ = s.cfg.Store.Put([]byte(announcedKey), raw) // lost, it costs one more announcement
	}
}

func (s *Service) loadAnnounced() {
	raw, err := s.cfg.Store.Get([]byte(announcedKey))
	if err != nil {
		return
	}
	var kept map[string]string
	if json.Unmarshal(raw, &kept) != nil {
		return
	}
	for c, q := range kept {
		cb, err1 := hex.DecodeString(c)
		qb, err2 := hex.DecodeString(q)
		if err1 != nil || err2 != nil || len(cb) != 32 || len(qb) != 16 || len(s.announced) >= maxAnnounced {
			continue
		}
		s.announced[[32]byte(cb)] = [16]byte(qb)
	}
}

// AnnounceQueue tells a contact where this node receives mail while away (services.md 5.2). It is
// sent as an end-to-end message like any other, and again whenever the queue rotates.
func (s *Service) AnnounceQueue(to [32]byte, q mailbox.QueueRef, card []byte) error {
	msg := &chatpb.PersonalMessageProto{Control: &chatpb.Control{Kind: &chatpb.Control_Mailbox{Mailbox: &chatpb.MailboxQueue{
		Relay: q.Relay[:], Queue: q.Queue[:], NotAfter: uint64(q.Expires.Unix()), RelayCard: card,
	}}}}
	_, err := s.enqueue(to, msg, false)
	return err
}

// Expires says when an outgoing message that is not delivered by then is given up: seven days after it
// was queued, or after it was handed to a mailbox.
func (s *Service) Expires(id [16]byte) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.items[id]
	if !ok || !it.active() {
		return time.Time{}, false
	}
	if it.Until != 0 {
		return time.Unix(0, it.Until), true
	}
	if it.State == StateMailbox {
		return time.Unix(it.Since, 0).Add(mailboxFor), true
	}
	return time.Unix(it.Created, 0).Add(outboxLife), true
}

// Contact says whether the account is a contact, as the host tells it.
func (s *Service) Contact(node [32]byte) bool {
	if s.cfg.IsContact == nil {
		Journal(s.cfg.Log, "contact", "state", "refused", "from", ShortID(node[:]), "reason", "no-contact-check")
		return false
	}
	return s.cfg.IsContact(node)
}
