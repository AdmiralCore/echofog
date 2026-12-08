package call

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/bridge"
	"github.com/echofog/echofog-core/internal/services/call/internal/calllog"
	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/events"
)

var (
	ErrCallAlreadyActive = errors.New("call session is already active")
	ErrNotInCall         = errors.New("not currently in a call")
	ErrInvalidRoomKey    = errors.New("room key must be 32 bytes")
	ErrSpoofedSender     = errors.New("call signal sender does not match the transport peer")
	ErrNoLocalStream     = errors.New("stream is not broadcast by this node")
	ErrNotWatching       = errors.New("this node does not receive that stream")
	ErrSelfReport        = errors.New("you cannot report yourself")
)

// Timing of the room protocol. The coordinator heartbeat doubles as the parent-liveness pulse
// because it is flooded down the voice tree.
const (
	tickInterval            = 100 * time.Millisecond
	coordHeartbeatInterval  = 200 * time.Millisecond
	memberHeartbeatInterval = 500 * time.Millisecond
	memberTimeout           = 2500 * time.Millisecond
	parentTimeout           = 800 * time.Millisecond
	coordinatorTimeout      = 2000 * time.Millisecond
	// rejoinGrace stretches coordinatorTimeout for a member that asked to be admitted again
	rejoinGrace = 3
	// formerHeartbeatWindow is how long a coordinator that took over heartbeats its predecessor
	// directly, until that one is admitted again
	formerHeartbeatWindow = 30 * time.Second
	electionWait          = 1500 * time.Millisecond
	joinRetryInterval     = time.Second
	reconcileInterval     = time.Second
	pingInterval          = 300 * time.Millisecond
	keyframeMinInterval   = 300 * time.Millisecond
	// keyframeServeInterval is the least between two IDRs of our encoder asked for: each one is huge
	// at 4K, and the frames right after it get starved into blur. It is also the longest a request
	// waits.
	keyframeServeInterval = 2 * time.Second
	// Requests for our stream are gathered into one key picture (viewers who join or come back
	// together): it is made when none came for keyframeGather, keyframeGatherMax after the first at
	// the latest. keyframesPerMinute is what an ordinary minute holds: the periodic ones of the
	// rewind buffers stop short of it; requests are served whatever it says.
	keyframeGather     = 300 * time.Millisecond
	keyframeGatherMax  = 1500 * time.Millisecond
	keyframesPerMinute = 7
	// weakKeyframeInterval: how often a weak viewer's keyframe requests go on. It loses much of
	// the stream and would ask all the time, and every keyframe it got would be every viewer's.
	weakKeyframeInterval = 5 * time.Second
	seenFloodTTL         = 10 * time.Second
	syncRequestInterval  = time.Second
	connectRetryInterval = 2 * time.Second
	// streamFeederTimeout: feeders pulse every 250 ms, so 700 ms of silence means the link is dead.
	streamFeederTimeout = 700 * time.Millisecond
	reparentRetry       = time.Second
	// parentLostRetry: how often a member with a silent voice parent repeats ParentLost.
	parentLostRetry = time.Second
	reportWindow    = 10 * time.Minute
	// backdropFloodInterval: the coordinator sends the manifest again for changed tile backdrops
	// at most this often, however often members change them.
	backdropFloodInterval = time.Second
)

// The watchdogs above are tuned for direct links. A peer reached only through a relay circuit (a
// symmetric NAT, common on mobile networks) has an extra hop that hiccups, and a circuit that died
// takes a few seconds to be found and replaced; on direct timings every such hiccup would remove
// the member or start an election and split the room. So the watchdogs watching such a peer wait
// longer.
const (
	relayMemberTimeout      = 8 * time.Second
	relayParentTimeout      = 2 * time.Second
	relayCoordinatorTimeout = 6 * time.Second
	relayElectionWait       = 3 * time.Second
	relayFeederTimeout      = 2 * time.Second
)

// PeerConnector dials a room member that is not directly connected yet.
type PeerConnector func(ctx context.Context, peer types.PeerID) error

type floodKey struct {
	sender types.PeerID
	msgID  uint64
}

// ActiveRoomState tracks the state of the connected room.
type ActiveRoomState struct {
	cut map[types.PeerID]bool // out of the group by this node's log: nothing of theirs is taken

	CallID        string
	Coordinator   types.PeerID
	IsCoordinator bool
	Epoch         uint64
	RoomKey       []byte
	// JoinSalt is 16 fresh bytes of the latest join attempt: call/2 refuses a join without one
	// (ValidateJoin), and the member media keys derive from it (services.md 9.1). Every JOIN
	// attempt makes a new one (rotateJoinSaltLocked).
	JoinSalt []byte
	// AdmittedSalt is the join_salt of the JOIN the coordinator admitted, as its manifest echoes
	// it: a member heartbeat carries this one, so a JOIN lost after a rotation does not silence the
	// member until the voice tree notices.
	AdmittedSalt   []byte
	VoiceManifest  *tree.TreeManifest
	StreamEngine   *tree.StreamTreeEngine
	Dispatcher     *media.MediaDispatcher
	Bridge         *bridge.LocalMediaBridge
	LastCoordPulse time.Time // any proof the coordinator is alive
	coordMoved     time.Time // when the way to the coordinator last changed
	LastTreePulse  time.Time // coordinator heartbeat received from our upstream
	ConnectedPeers map[types.PeerID]tree.PeerNodeProfile
	MyProfile      tree.PeerNodeProfile
	Cancel         context.CancelFunc

	joined, everJoined, usingStandby bool

	memberSeen        map[types.PeerID]time.Time
	reportedLost      map[types.PeerID]time.Time                  // coordinator: relays whose children lost them
	reports           map[types.PeerID]map[types.PeerID]time.Time // coordinator: target -> reporter -> when
	banned            map[types.PeerID]bool                       // coordinator: kicked members
	reparentAsked     map[string]time.Time                        // member: stream -> last reparent request
	suspects          map[types.PeerID]bool
	candidate         types.PeerID
	candidateDeadline time.Time

	// rewind keeps what the viewer received of the streams it watches (manager_rewind.go)
	rewind *rewindHub

	localStreams map[string]signaling.StreamAnnouncePayload
	localByRole  map[string]string // bridge capture role ("camera"/"screen") -> local stream ID
	// oneViewer holds the layers rule of each of our streams (layers_one.go)
	oneViewer map[string]*oneViewerState
	watching  map[string]bool
	announces map[string]signaling.StreamAnnouncePayload
	// registeredAt is when we last asked to register each stream of ours, and doubts what the
	// coordinator's heartbeats say against the streams we hold (streamsync.go)
	registeredAt map[string]time.Time
	doubts       streamDoubts

	seen           map[floodKey]time.Time
	keyframeSent   map[string]time.Time
	keyframeServed map[string]time.Time
	// keyframeOwed holds our streams with keyframe requests not served yet (keyframeTickLocked);
	// keyframeLog when the key pictures of the last minute were asked of the encoder
	keyframeOwed map[string]keyframeAsk
	keyframeLog  map[string][]time.Time
	// keyframeUpOwed holds the streams we relay with a child's keyframe request that came inside
	// keyframeMinInterval of our last request up: it goes up when the interval is over (keyframeTickLocked)
	keyframeUpOwed map[string]struct{}
	// refUp holds what we pass up the streams we relay of ref_invalidate (manager_refinv.go)
	refUp    map[string]*refUpState
	refFrom  map[refChild][]time.Time // ref_invalidate taken from each child in the last second
	sendRate sendRateState
	// pressure is what the rate control reads as its own send queue (videoPressure); nil: the
	// dispatcher's outbox. Only the stream simulator sets it, to its model of the carrier.
	pressure func() (dropped uint64, backlog int)
	// offered is what the rate control reads as the video its encoders produced, bytes so far
	// (offeredBytes); nil: the dispatcher's count.
	offered func() uint64
	// queueDelay replaces the age of the oldest packet of the dispatcher's send queue (the simulator)
	queueDelay func() time.Duration
	// feedback holds the latest path report of each child on each stream (feedback.go)
	feedback     map[string]map[types.PeerID]viewerReport
	lastFeedback time.Time
	// paths holds, for our own streams, each viewer's recent grades and whether it is weak
	paths map[string]map[types.PeerID]*viewerPath
	// the parity share of each local stream (fecshare.go)
	fec map[string]*fecShare
	// weakKeyframe is when a keyframe a weak viewer asked for was last passed on, by stream
	weakKeyframe map[string]time.Time
	// layers holds the temporal layers of each child on each stream we send on (layers.go), and
	// ownLevel our own path on each stream we watch, from our last report
	layers   map[string]map[types.PeerID]*childLayers
	ownLevel map[string]media.Congestion
	// sentFeedback is the report last sent up on each watched stream
	sentFeedback map[string]media.Feedback
	// what the stream events told last: the path to each member, the drops and when
	seenPaths     map[types.PeerID]seenPath
	mediaPaths    map[types.PeerID]seenPath // the last path there was, through times without one
	overflowAt    time.Time
	overflowDrops transport.LinkDrops
	overflowVideo uint64
	// keyframesAsked counts the key pictures this node asked for on each stream it watches
	keyframesAsked map[string]uint64

	lastJoin, lastMemberHB, lastCoordHB, lastPing, lastReconcile, lastSeenGC, lastSyncReq, lastParentLost time.Time

	// For the log: when the room was entered, and the media counters at the last periodic line.
	startedAt    time.Time
	waitingSince time.Time // when this node last started waiting for a place in the voice tree
	// formerCoordinator is the coordinator this node took over from. Alone in the room, it keeps
	// knocking there: a member cut off for a few seconds elects itself, and without the knock it
	// stayed alone in a call of its own while the others went on without it.
	formerCoordinator types.PeerID

	// Media key rotation (mediakey.go): this node's key exchange key for the call, the members'
	// (coordinator), the newest key epoch taken or handed out and from whom, when the coordinator
	// hands out the next key, and since when this node leads.
	kxPriv          *ecdh.PrivateKey
	memberKX        map[types.PeerID][]byte
	signPriv        ed25519.PrivateKey          // this node's unit signing key for the call
	signalLinks     map[types.PeerID]signalLink // sealed signal keys by peer, see signalseal.go
	memberSK        map[types.PeerID][]byte     // coordinator: the members' signing keys
	keyEpoch        uint64
	keyFrom         types.PeerID
	rekeyAt         time.Time
	coordSince      time.Time
	lastRejoinProbe time.Time
	lastStatsLog    time.Time
	lastStats       media.DispatcherStats
	lastDrops       transport.LinkDrops
	// pendingKeys holds keys sent by a coordinator we do not follow yet (we still think we lead
	// the call); the one from the coordinator we yield to is applied then (mediakey.go)
	pendingKeys map[types.PeerID]pendingMediaKey
	// timedOut remembers members dropped for a network reason and the key epoch they had when
	// dropped: one taken back in before any rotation still speaks the room's key (mediakey.go)
	timedOut map[types.PeerID]uint64
	// takenOver are those left out when this node took the lead: they count among the members it lost.
	takenOver map[types.PeerID]bool
	// leadSpoke is, for each coordinator this node took signals of the lead from, the latest time it stamped on
	// one; handovers are those taken. Both last as long as the room: any member holds a copy of a handover.
	leadSpoke map[types.PeerID]int64
	handovers map[floodKey]bool
	// The newest key handed out, for resends and for a member taken in while others confirm it,
	// and the members that have not confirmed it yet (mediakey.go)
	mediaKey          []byte
	mediaKeyEpoch     uint64
	prevMediaKey      []byte
	prevMediaKeyEpoch uint64
	keyWait           map[types.PeerID]struct{}
	keyWaitEpoch      uint64
	keyWaitSince      time.Time
	lastKeyResend     time.Time
	mediaKeySigners   map[types.PeerID][]byte
	unsignedSince     time.Time               // since when the coordinator of a stage has been named no signer (a coordinator that cannot sign is replaced)
	keySigners        map[types.PeerID][]byte // the signers of the key this node speaks now, from the coordinator (stage: who can sign)

	// coordinator: a member's tile backdrop changed since the manifest last went out
	backdropsChanged  bool
	lastBackdropFlood time.Time

	// the speaking indicator of a constant voice (voice_cbr.go): what the window said last, and when it goes next
	vadSpeaking bool
	vadDue      time.Time
}

// videoPressure is how much video the room's send queue has dropped so far and its deepest queue
// now (rate.go): the pressure set on the room, else the dispatcher's outbox.
func (room *ActiveRoomState) videoPressure() (dropped uint64, backlog int) {
	if room.pressure != nil {
		return room.pressure()
	}
	return room.Dispatcher.VideoPressure()
}

// videoQueueDelay is how long video waits in the send queue to every child of our own streams: the delay set on
// the room, else the dispatcher's outbox.
func (room *ActiveRoomState) videoQueueDelay(self types.PeerID) time.Duration {
	if room.queueDelay != nil {
		return room.queueDelay()
	}
	var kids []types.PeerID
	for id := range room.localStreams {
		kids = append(kids, room.StreamEngine.GetDownstream(id, self)...)
	}
	return room.Dispatcher.VideoQueueDelayFor(kids)
}

// offeredBytes is the video the node's own streams were given to send, bytes so far: the one set
// on the room, else the dispatcher's count.
func (room *ActiveRoomState) offeredBytes() uint64 {
	if room.offered != nil {
		return room.offered()
	}
	return room.Dispatcher.LocalVideoBytes()
}

// RoomSnapshot is a read-only view of the room, for UI and tests.
type RoomSnapshot struct {
	CallID        string
	Coordinator   types.PeerID
	IsCoordinator bool
	Epoch         uint64
	Joined        bool
	Members       []types.PeerID
	Streams       []string
	// Backdrops: the tile backdrop of each member that chose one
	Backdrops map[types.PeerID]string
}

// CallManager orchestrates Voice Backbone Trees and On-Demand Multi-Stream Video Trees.
type CallManager struct {
	memberGate func(roomID string, peer types.PeerID) bool // see SetMemberGate
	memberGone func(roomID string, peer types.PeerID) bool

	usage usageMeter // what the process takes, for the stream statistics

	// whispering is the whisper gate (SetWhispering): the room hears silence while it is on.
	whispering atomic.Bool
	// voiceConstant: the window's microphone encodes at a constant bitrate (voice_cbr.go), as its answer said.
	voiceConstant atomic.Bool
	// micMuted: the window closed its microphone.
	micMuted atomic.Bool
	mu       sync.RWMutex
	// beforeLayers makes this node report the way nodes from before temporal layers do (tests)
	beforeLayers bool
	logger       *slog.Logger
	// treeLog carries voice and stream tree changes, so the topology timeline reads on its own.
	treeLog *slog.Logger
	// lim folds repeating lines (rejected signals, failed publishes, retries) into one per key.
	lim *calllog.Limiter
	// boundDrops counts requests dropped at a bound (bounds.go)
	boundDrops atomic.Uint64

	selfID types.PeerID
	sender media.FrameSender
	signer signaling.Signer

	activeRoom *ActiveRoomState
	// lifeCtx is the node's lifecycle every room lives inside: a room's loop ends with it, so a
	// node that stops takes its rooms with it (CALLS-STOP-1). A manager built without one (the
	// in-memory layers of other tests) keeps a room until LeaveRoom or Stop.
	lifeCtx context.Context
	// ownLife cancels the fallback lifecycle of a manager that was never given a node's: Stop ends
	// the rooms of such a manager too.
	ownLife context.CancelFunc
	// plainSignals sends every signal unsealed: on call/2 the session already seals them end to end
	// and each signal is a typed, signed CallSignal that sealed bytes could not be mapped to.
	plainSignals bool
	// signDir is the receiver's own map of the signing keys members announced, signedOnly the stage rule (CALL-SIGN-1).
	signDir    SignDirectory
	signedOnly bool
	stageJudge media.StageJudge // who may speak in this call (nil: everybody); a state of the call, forgotten with it (stage.md §6.3, M6)
	stageMuted atomic.Bool      // the local node is a listener in a stage (stage.md §6.1)
	// olderNode makes this node act as a version before media key rotation (tests only).
	olderNode bool
	// unsignedNode makes it act as a version with rotation but before unit signatures (tests only).
	unsignedNode bool
	// doors is the door of a voice room (MSG-KNOCK-1b): the app layer's view of the group and what this
	// node holds for the calls that have a door. See manager_door.go.
	doors   doorState
	emitter events.Emitter

	connector  PeerConnector
	connecting map[types.PeerID]time.Time

	// now is the manager's wall clock; tests may replace it so events carry a time they
	// control. Everything that schedules from an event goes through it; the room ticker
	// still uses the real ticker time.
	now func() time.Time
	// tickGate is held for the length of one tick of the room loop, what the tick sends included; a test
	// that drives time itself keeps it, and the loop waits.
	tickGate sync.Mutex

	pending []func()

	// encoders are captures encoded outside the webview, by capture role (see SetLocalEncoder)
	encoders map[string]LocalEncoder
	// adaptiveLayers: the call sets the temporal layers of an encoder by who watches (layers_one.go)
	adaptiveLayers bool
	// preview decides which packets of our own screen the preview takes (preview_gate.go); only the
	// capture's publish goroutine uses it
	preview previewGate
	// userKeyframeAt is when the window last asked for a key picture of a stream (RequestKeyframe, FREEZE-PLI-1)
	userKeyframeAt map[string]time.Time

	// rewindCfg is what the app set for going back in a stream; a room takes it when it starts
	rewindCfg rewindConfig

	// refSrc is what our captures have sent, for ref_invalidate (manager_refinv.go)
	refSrc refSources

	keyframesServed atomic.Uint64
	// key pictures asked of our own encoder by reason (PIC-KF-0)
	keyAskViewer, keyAskRewind, keyAskUser atomic.Uint64
	// roomLoops counts the room loops still running: a manager outside a call has none. The node
	// checks it when it stops, so that a room does not outlive the node it was joined on.
	roomLoops atomic.Int64

	// UI / Application Callbacks
	OnActiveSpeaker func(speaker types.PeerID, speaking bool, db float32)
	// OnWhisperRTP takes the RTP packets of the whisper bridge role (vwhisper.md §7.3); they never reach the room.
	OnWhisperRTP         func(payload []byte)
	OnStreamAnnounced    func(streamID string, broadcaster types.PeerID, mediaType string, bitrate int)
	OnStreamInfo         func(info signaling.StreamAnnouncePayload)
	OnStreamClosed       func(streamID string)
	OnCoordinatorChanged func(newCoordinator types.PeerID, epoch uint64)
	OnTopologyUpdated    func(manifest *tree.TreeManifest)
	// OnKeyframeRequest fires on the broadcaster when a viewer needs a fresh keyframe.
	OnKeyframeRequest func(streamID string)
	// OnMedia receives every decrypted unit delivered to this node (recording, tests, SDK).
	OnMedia func(packet *media.MediaPacket)
	// OnMediaLink reports that the link to the UI's media was lost (false) or is up (true).
	OnMediaLink func(up bool)

	// OnMediaSlot reports which remote speaker/stream plays on which UI track.
	OnMediaSlot func(ev bridge.SlotEvent)
	// OnKicked fires when the room voted this node out.
	OnKicked func(reason string)
	// OnMemberKicked fires on the coordinator when it removes a reported member.
	OnMemberKicked func(peer types.PeerID)
}

// NewCallManager initializes the CallManager over the node's transport. A nil transport is only
// acceptable for a manager that never joins a call; a nil signer disables signal signatures,
// which is only acceptable for in-memory tests.
func NewCallManager(tr transport.Transport, signer signaling.Signer, selfID types.PeerID) *CallManager {
	var sender media.FrameSender
	if tr != nil {
		sender = tr
	}
	cm := newCallManager(sender, signer, selfID)

	if tr != nil {
		// The transport would log every handler error without a limit, which a bad peer turns
		// into a flood; the call layer logs them itself, rate limited and with call context.
		tr.RegisterFastFrameHandler(transport.Signal, cm.inbound("signal", cm.handleIncomingSignaling))
		tr.RegisterFastFrameHandler(transport.SignalLossy, cm.inbound("signal", cm.handleIncomingSignaling))
		tr.RegisterFastFrameHandler(transport.MediaAudio, cm.inbound("audio", cm.handleIncomingAudio))
		tr.RegisterFastFrameHandler(transport.MediaVideo, cm.inbound("video", cm.handleIncomingVideo))
	}
	return cm
}

// relayedLocked: this node reaches peer only through a relay circuit, not over a direct link.
func (m *CallManager) relayedLocked(peer types.PeerID) bool {
	r, ok := m.sender.(transport.RelayAware)
	return ok && peer != m.selfID && peer != (types.PeerID{}) && r.Relayed(peer)
}

// waitLocked is how long a watchdog watching peer waits: direct, or relayed when peer is reached
// only through a relay.
func (m *CallManager) waitLocked(peer types.PeerID, direct, relayed time.Duration) time.Duration {
	if m.relayedLocked(peer) {
		return relayed
	}
	return direct
}

// newCallManager builds a manager over an arbitrary transport. A nil signer disables signal
// signatures, which is only acceptable for in-memory tests.
func newCallManager(sender media.FrameSender, signer signaling.Signer, selfID types.PeerID) *CallManager {
	life, ownLife := context.WithCancel(context.Background())
	cfg := defaultRewindConfig()
	startupRewindCleanup(cfg)
	return &CallManager{
		logger:         slog.Default().With("component", "call"),
		treeLog:        slog.Default().With("component", "call-tree"),
		lim:            calllog.New(calllog.Every),
		selfID:         selfID,
		sender:         sender,
		signer:         signer,
		connecting:     make(map[types.PeerID]time.Time),
		encoders:       make(map[string]LocalEncoder),
		adaptiveLayers: adaptiveLayersWanted(),
		now:            time.Now,
		rewindCfg:      cfg,
		lifeCtx:        life,
		ownLife:        ownLife,
	}
}

// SetPlainSignals makes the manager send its signals unsealed (call/2 carries them sealed by the
// session). It must be set before joining a room.
func (m *CallManager) SetPlainSignals(on bool) {
	m.mu.Lock()
	m.plainSignals = on
	m.mu.Unlock()
}

// Name identifies this service (it implements the node's service interface).
func (m *CallManager) Name() string { return "CallManager" }

// RoomsAlive reports how many room loops run: zero outside a call and after the node stopped.
func (m *CallManager) RoomsAlive() int { return int(m.roomLoops.Load()) }

// Start takes the node's lifecycle: a room lives no longer than the node it was joined on. The
// service start of a v1 node and the v2 runtime both pass their own context here.
func (m *CallManager) Start(ctx context.Context) error {
	if ctx != nil {
		m.mu.Lock()
		m.lifeCtx = ctx
		m.mu.Unlock()
	}
	return nil
}

// Stop leaves the current room, if any, and ends the manager's own lifecycle: no room of a stopped
// node keeps running.
func (m *CallManager) Stop() error {
	err := m.LeaveRoom()
	m.mu.Lock()
	cancel := m.ownLife
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return err
}

// SetPeerConnector lets the call layer dial tree neighbours it is not connected to yet.
func (m *CallManager) SetPeerConnector(c PeerConnector) {
	m.mu.Lock()
	m.connector = c
	m.mu.Unlock()
}

func (m *CallManager) dispatcher() *media.MediaDispatcher {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.activeRoom == nil {
		return nil
	}
	return m.activeRoom.Dispatcher
}

// later queues a callback to run after the manager lock is released, so UI handlers may
// safely call back into the manager.
func (m *CallManager) later(fn func()) { m.pending = append(m.pending, fn) }

func (m *CallManager) unlockAndFlush() {
	fns := m.pending
	m.pending = nil
	m.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

func decodePayload[T any](data []byte, target *T) error {
	var val T
	if err := json.Unmarshal(data, &val); err != nil {
		return err
	}
	*target = val
	return nil
}

// SetEmitter attaches the node event bus for call telemetry
func (m *CallManager) SetEmitter(e events.Emitter) {
	m.mu.Lock()
	m.emitter = e
	m.mu.Unlock()
}

// emit is called with m.mu held, so it reads emitter without locking.
func (m *CallManager) emit(topic string, payload any) {
	if m.emitter != nil {
		m.emitter.Emit(topic, payload)
	}
}
