// Package app is the application layer of a v2 desktop node (T11.2): start and stop of the
// runtime, the access mode (public or hidden), links (contact, invitation with an access term,
// opening, preview), passes, contacts, the network status and the connection report.
//
// It does not import pkg/node (AD6/AD8); pkg/api/node turns its types into the DTOs of the
// frontend. Everything the package needs from the runtime sits behind two small interfaces, so the
// package is tested without a desktop and without a network.
package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/routepolicy"
	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/echofog/echofog-core/pkg/api/types"
)

var (
	// ErrRunning reports Start on a running app.
	ErrRunning = errors.New("app: already running")
	// ErrMode reports a mode other than public or hidden.
	ErrMode = errors.New("app: unknown access mode")
	// ErrNotHidden reports an invitation request on a public node.
	ErrNotHidden = errors.New("app: invitations need a hidden node")
	// ErrSelf reports a link to this very node.
	ErrSelf = errors.New("app: link to this node")
	// ErrBlocked reports a link to a blocked contact.
	ErrBlocked = errors.New("app: contact is blocked")
	// ErrAlias reports an alias that is empty, too long or has control characters.
	ErrAlias = errors.New("app: bad alias")
	// ErrNoContact reports an unknown contact.
	ErrNoContact = errors.New("app: no such contact")
	// ErrNoPass reports an unknown pass.
	ErrNoPass = errors.New("app: no such pass")
	// ErrNoWay: no shared space tells how to reach the account of a key.
	ErrNoWay = errors.New("app: no way to the account")
	// ErrLinkNotRevocable: the contact link of a node with a listener is its public card.
	ErrLinkNotRevocable = errors.New("app: the contact link cannot be revoked")
	// ErrTooManyBlocked reports a block of a node that is no contact beyond the limit.
	ErrTooManyBlocked = errors.New("app: too many blocked")
	// ErrTooManyContacts reports a new contact beyond the limit.
	ErrTooManyContacts = errors.New("app: too many contacts")
	// ErrRequest reports a request with a bad term or count.
	ErrRequest = errors.New("app: bad request")
)

// Mode is the access mode of the node (the desktop offers these two).
type Mode string

const (
	// ModePublic: the node has a public card and a standing contact link.
	ModePublic Mode = "public"
	// ModeHidden: the node has no public card; people come in by invitations.
	ModeHidden Mode = "hidden"
)

// Runtime is the part of *node.Runtime the app uses.
type Runtime interface {
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	Status() node.Status
	NetClass() routepolicy.NetClass
	RouteReport(peer node.DeviceID) (node.RouteReport, bool)
	AccessList(ctx context.Context) ([]access.Info, error)
	RevokeAccess(ctx context.Context, id access.PassID) (*access.RevokeResult, error)
	ExtendAccess(ctx context.Context, id access.PassID, d time.Duration) (access.Info, error)
	RotateAccessKeys(ctx context.Context) (*access.Rotation, error)
}

// Links is the part of *links.Service the app uses.
type Links interface {
	ContactLink(ctx context.Context) (*links.Link, error)
	ContactLinkEpoch(ctx context.Context, epoch []byte) (*links.Link, error)
	Invite(ctx context.Context, opt access.MintOptions) (*links.Invitation, error)
	Open(link string) (*links.Preview, error)
	Redeem(ctx context.Context, link string) (node.Peer, error)
}

// Chat is the part of the chat service the contact knock uses.
type Chat interface {
	Send(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) ([16]byte, error)
}

// Clock is the node's corrected clock.
type Clock interface{ Now() time.Time }

// Config configures an App.
type Config struct {
	Runtime Runtime
	Links   Links
	// Store keeps the app's own records (contacts, the saved mode). Required.
	Store store.KV
	Clock Clock
	// InCall says whether a call is going on here: the history sync between own devices waits then. Nil: never.
	InCall func() bool
	// MemberFresh says whether, by this node's own copy of the group log, a member joined the group less than 10
	// minutes ago, in a group that was older than that when it joined (dice.md section 7.6); nil: nobody is fresh.
	MemberFresh func(group string, node [32]byte) bool // nil: the node's own record (diceguard.go)
	// Impaired says whether this node was itself in trouble since t: another network, asleep, short of sessions
	// (dice.md section 7.7); nil: never.
	Impaired func(since time.Time) bool
	// MaxContacts bounds the contact list; zero means 10000. A link beyond it is refused before
	// anything is dialed.
	MaxContacts int
	// Chat sends knocks; nil disables Knock and the answers to knocks.
	Chat Chat
	// OwnCard returns the node's current peer card envelope, the answer to a knock.
	OwnCard func() ([]byte, bool)
	// IngestCard receives the card a contact answered a knock with. The receiver verifies it
	// (objects.VerifyCard, the account must be the sender); the app only passes bounded bytes
	// from contacts.
	IngestCard func(from [32]byte, envelope []byte)
	// Convs is the conversation engine behind the chats; nil turns the chat calls off.
	Convs Convs
	// PubOf finds the account key behind a node ID (the directory); chats need it to open a
	// direct conversation.
	PubOf func(ctx context.Context, node [32]byte) ([32]byte, error)
	// Groups is the register of the groups this node is in; the conversation engine is built with its
	// rules (Rules, Conv, Members, SharedGroups). Nil turns the group calls off.
	Groups *GroupBook
	// LinkChannel is where a device being linked and this one meet (devlink); nil turns LinkScan off.
	LinkChannel devlink.Channel
	// LinkRoot gives the root of the account's key tree (64 bytes: key and chain code, identity.FromMaster) to the device link; the
	// host holds it (the node does not). The caller wipes the slice. nil turns linking off.
	LinkRoot func() ([]byte, error)
	// LinkAuth asks the app password again before the root leaves, though the profile is unlocked; nil: the host has none.
	LinkAuth func(password string) error
	// TakeOverAuth is the same before the account is taken over (1052); nil: the host cannot, and it is refused.
	TakeOverAuth func(password string) error
	// Voice is the live roster of the voice rooms; nil turns GroupVoice off.
	Voice VoiceRooms
	// States tells the delivery state of the own messages; nil leaves them without one.
	States StateSource
	// ReadAfter runs fn after d and returns what cancels it: the pause between two read receipts of a chat
	// (nil: a timer).
	ReadAfter func(d time.Duration, fn func()) (stop func())
	// ProfileAfter runs fn after d and returns what cancels it: the gathering of the changes of the own
	// profile and the ten minutes between two of its records (nil: a timer).
	ProfileAfter func(d time.Duration, fn func()) (stop func())
	// Self is this node's account node ID, to refuse a link to oneself.
	Self [32]byte
	// CallPeer is this node's device ID in the call layer: a v2 call names its media coordinator by
	// it, while an announcement names the account (Self) that owns the call. Zero: the account peer
	// ID, which is what a v1 call names.
	CallPeer types.PeerID
	// StageCoalesce is how long the issuer of a stage gathers changes into one roster (stage.md §3.3): zero means 500 ms, negative
	// turns the window and the repeats of a removal off (tests).
	StageCoalesce time.Duration
	// DoorSign signs with the account key, and DoorPub is its public key: an opener signs the tickets of the
	// door of a voice room with them (MSG-KNOCK-1b). Nil turns opening off; the node can still knock.
	DoorSign func([]byte) ([]byte, error)
	DoorPub  [32]byte
	// Files holds the files this node sends (*files.Server); nil turns sending off.
	Files FileHolder
	// FileNet fetches a file from its sender (FetchOver builds the usual one); nil turns receiving off.
	FileNet FileNet
	// FileDir is where received files go. FileLimits bound sizes and numbers; FileFree reports free
	// disk space (nil: the system's); FileWait waits between retries of a fetch (nil: a timer).
	FileDir string
	// DiskDir is the folder whose disk is watched for room (disk.go); "" watches that of FileDir.
	DiskDir    string
	FileLimits FileLimits
	FileFree   func(dir string) (uint64, error)
	FileWait   func(ctx context.Context, d time.Duration) bool
	// StorageDirs name the folders the Storage screen sizes: the conversation history, the node's database, the logs (storage.go).
	StorageDirs []StorageDir
	// HistoryKV is the namespace of the conversation log. It lives inside the node's database, so its bytes count as the
	// history and are taken off the database (storage.go).
	HistoryKV store.KV
	// Prefs holds the notification settings and followed threads of this device; nil turns them off.
	Prefs *convsync.Prefs
	// VerifyCard checks the card a contact answered a knock with: true when it is a valid card of
	// that account. Nil: the real check (objects.VerifyCard, the card's account is the sender).
	VerifyCard func(from [32]byte, envelope []byte) bool
	// Exit dials the exit a link names (the runtime's ExitClient behind a card); nil turns the VPN off.
	// VPNListen is the address of the local proxy, "127.0.0.1:1080" when empty.
	Exit      ExitDialer
	VPNListen string
	// ExitHost runs the exit of this node (T10.9); nil turns it off.
	ExitHost ExitHost
	// WholeComputer holds the drivers of the whole-computer mode with its kill switch (T10.6b); nil
	// turns the mode off.
	WholeComputer *WholeComputerConfig
	// CallCooldown is the least time between two new calls announced by one member of a group; zero means
	// 30 s, negative turns it off. MaxGroupCalls bounds the calls going on at once in one group (its own
	// and its voice rooms'); zero means 16. A call beyond either is not shown: silence.
	CallCooldown  time.Duration
	MaxGroupCalls int
	// JoinHost is the join page (host and path) for the https form of group invitations ("": none).
	JoinHost string
	// Mode is the mode the node was built in; Version is the app version shown in the report.
	Mode    Mode
	Version string
}

// App is the application layer of one node. It is safe for concurrent use.
type App struct {
	ring *Ring   // the one-to-one calls (callring.go)
	own  ownSync // what the devices of the account tell each other (owndev.go)
	hist histState

	gate gate // who may write, and the bounds of message requests (gate.go)

	cfg Config

	lc      sync.Mutex // serializes Start and Stop
	running atomic.Bool
	cmu     sync.Mutex // contacts: read-modify-write
	lines   sync.Mutex // the local lines of the chats
	kmu     sync.Mutex // knock answers: last answer per contact
	knocked map[[32]byte]time.Time
	asked   map[[32]byte]time.Time // knocks sent and not yet answered, by contact
	ntc     notices                // notices for the UI (notice.go)
	disk    diskWatch              // the room on the disk (disk.go)
	chats   chatState
	rr      readReceipts // read receipts of the direct chats (readrcpt.go)
	hmu     sync.Mutex   // history handed to newcomers: when, per group and key
	handed  map[string]handedRec
	refused map[string]refusals // group/key: the refusals of an admission that went to it lately
	// refusedHere is when this node was refused a link of a group last, by group/nonce (refusedLately)
	refusedHere map[string]time.Time
	handRate    map[string]*handBucket // per group, under hmu
	handQueue   map[string][]joinWait  // per group, the join requests that wait; under hmu
	handRead    int                    // histories read from a log for newcomers; under hmu
	handHist    map[string]handHistory // per group, the history read last for a newcomer; under hmu
	reqMu       sync.Mutex             // a join request: the limits counted and the request written
	fx          fileState
	st          storageState
	ph          phoneSeen // when this node first saw the entries of a telephone game (phone.go)
	dg          diceGuard // what the dice ask of the node: who is fresh, and whether the node was in trouble
	gev         groupEvents
	vpn         vpnState
	exit        exitState
	whole       wholeState
	gc          callBook
	jr          joinState                       // the repeats of the join messages (groupjoin.go)
	pt          profileTimers                   // the waits of the own profile (member_profile_window.go)
	spc         spaceState                      // the ways between members of spaces (spaceways.go)
	jc          joinCompareState                // the comparisons after our joins (groupcompare.go)
	wh          atomic.Pointer[whisperHolder]   // who says what this node announces of whisper (whisper.go)
	sg          atomic.Pointer[signHolder]      // who says what signing key this node announces (signkeys.go)
	stg         atomic.Pointer[stageGateHolder] // the call layer's side of a stage (stage.go)
	stdev       atomic.Pointer[deviceResolver]  // how a call peer is mapped to its account (stage.go)
	sgl         atomic.Pointer[signListener]    // who is told when a member announces a new signing key
	sgMu        sync.Mutex                      // guards sgRe
	sgRe        map[string]*signRecheck         // per call: when its signers were last rechecked
	dr          doorRuntime                     // the door of a voice room (groupdoor.go)
	vmu         sync.Mutex                      // the saved exits and the history
	svmu        sync.Mutex                      // the saved messages and their count
	drmu        sync.Mutex                      // the drafts (drafts.go)
	svn         int
	svCounted   bool
	seen        seenSet    // messages already told as new
	lk          linkState  // the device being linked (devicelink.go)
	gu          guestState // the invitation of this node as a new device (guestlink.go)

	invites inviteBook
	// the call event types, see registry
	eventsOnce sync.Once
	events     *eventRegistry
}

// New creates an App.
func New(cfg Config) (*App, error) {
	switch {
	case cfg.Runtime == nil:
		return nil, errors.New("app: a runtime is required")
	case cfg.Links == nil:
		return nil, errors.New("app: a link service is required")
	case cfg.Store == nil:
		return nil, errors.New("app: a store is required")
	case cfg.Clock == nil:
		return nil, errors.New("app: a clock is required")
	}
	if cfg.Mode == "" {
		cfg.Mode = ModePublic
	}
	if !cfg.Mode.valid() {
		return nil, fmt.Errorf("%w: %q", ErrMode, cfg.Mode)
	}
	if err := checkLoopback(cfg.VPNListen); err != nil {
		return nil, err
	}
	a := &App{cfg: cfg}
	if cfg.Groups != nil && cfg.Convs != nil {
		cfg.Groups.attach(cfg.Convs.Log())
	}
	if cfg.Convs != nil {
		cfg.Convs.Log().OnChange(a.onLogChange)
	}
	a.attachSpaces()
	a.ring = a.newRing()
	return a, nil
}

func (m Mode) valid() bool { return m == ModePublic || m == ModeHidden }

// Start starts the runtime. A failed start leaves the app stopped.
func (a *App) Start(ctx context.Context) error {
	a.lc.Lock()
	defer a.lc.Unlock()
	if a.running.Load() {
		return ErrRunning
	}
	if err := a.cfg.Runtime.Start(ctx); err != nil {
		return err
	}
	a.running.Store(true)
	a.startTroubleWatch()
	a.resumeFiles()
	a.resumeProfileTimers()
	a.startJoinRetry()
	a.startJoinCompare()
	a.startSpaces()
	a.startSpaceRounds()
	a.startHistory()
	return nil
}

// Stop stops the runtime. Stopping a stopped app does nothing.
func (a *App) Stop(ctx context.Context) error {
	a.lc.Lock()
	defer a.lc.Unlock()
	if !a.running.Load() {
		return nil
	}
	a.running.Store(false)
	if a.ring != nil {
		a.ring.HangUpAll()
	}
	a.stopTroubleWatch()
	a.stopJoinRetry()
	a.stopProfileTimers()
	a.stopJoinCompare()
	a.stopSpaces()
	a.stopSpaceRounds()
	a.stopReads()
	a.stopHistory()
	a.stopFiles()
	return a.cfg.Runtime.Stop(ctx)
}

// Running reports whether the app started the runtime.
func (a *App) Running() bool { return a.running.Load() }
