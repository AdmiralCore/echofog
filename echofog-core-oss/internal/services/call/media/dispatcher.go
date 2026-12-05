package media

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"hash/fnv"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/internal/calllog"
	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/videolayer"
)

// LocalMediaConsumer receives decrypted media for playback in UI / WebRTC.
type LocalMediaConsumer interface {
	OnLocalAudio(packet *MediaPacket)
	OnLocalVideo(packet *MediaPacket)
}

const (
	voiceStreamID = "voice"
	// PulseInterval is how long a stream link may stay idle before the feeder sends a pulse.
	PulseInterval    = 250 * time.Millisecond
	housekeepingTick = 100 * time.Millisecond
)

type linkKey struct {
	streamID string
	feeder   types.PeerID
}

// DispatcherStats is a snapshot of the media counters, used by telemetry and tests.
type DispatcherStats struct {
	AudioDelivered   uint64
	VideoDelivered   uint64
	FragmentsRelayed uint64
	Duplicates       uint64
	DecryptFailures  uint64
	Forged           uint64 // units that opened but were not signed by the member they name
	StageDropped     uint64 // units of a broadcaster the stage judge does not let speak, dropped before reassembly (stage.md §6.2)
	SignerMismatch   uint64 // keys the coordinator named for a member that the member did not announce (CALL-SIGN-1)
	Malformed        uint64
	IncompleteUnits  uint64
	Retransmitted    uint64 // fragments resent to children from the retransmit ring
	NackedUnits      uint64 // lost units this node asked its parent to resend
	Recovered        uint64 // fragments rebuilt from FEC parity
	Outbox           OutboxStats
}

// maxForgotten bounds how many ended streams a dispatcher remembers.
const maxForgotten = 256

// StreamCounters is what one stream did on this node, for the summary logged when a call ends.
type StreamCounters struct {
	UnitsSent      uint64 // units this node broadcast on its own stream
	Delivered      uint64 // video units decrypted and played here
	Lost           uint64 // gaps that outlived the reorder window (each costs a keyframe request)
	Nacked         uint64 // lost units this node asked its parent to resend
	Retransmitted  uint64 // fragments resent to children from the ring
	Recovered      uint64 // lost fragments rebuilt here from FEC parity, without asking anybody
	SoundSent      uint64 // units of the stream's sound this node broadcast (a shared screen's audio)
	SoundDelivered uint64 // units of the stream's sound decrypted and played here
	LostUnits      uint64 // video units given up for good: no resend and no parity brought them
	ParitySent     uint64 // parity units this node sent for its own stream
	NackRepaired   uint64 // units that came after this node asked for them
	Late           uint64 // units that came after they were given up
	// RefAsked counts ref_invalidate signals asked for, RefRecovered the waits ended by a recovery
	// frame or a keyframe, RefFallback those given up to a keyframe request.
	RefAsked, RefRecovered, RefFallback uint64
	CutMiddle                           uint64 // frames of the middle layer left out of the picture whole: not all of one came
	CutTop                              uint64 // the same for the top layer, and those left out with a middle frame
}

// MediaDispatcher forwards media fragments along the call trees and delivers decrypted units
// to the local consumer. Every hop opens a unit before it relays it (see authenticate), so
// nothing forged travels further than the first member it reaches.
type MediaDispatcher struct {
	localVideoBytes atomic.Uint64
	arrival         rxStats
	// givenUp are the units given up lately: one that still comes is counted as late (under mu)
	givenUp map[ringKey]struct{}

	selfID       types.PeerID
	outbox       *Outbox
	consumer     LocalMediaConsumer
	streamEngine *tree.StreamTreeEngine

	mu      sync.RWMutex
	roomKey []byte // the invite's key: what everybody starts with, opened until roomKeyUntil
	// roomKeyUntil ends the room key's use once a media key came: RoomKeyGrace after the first one
	// (zero: no key came yet, the room key is the call's key).
	roomKeyUntil time.Time
	// The key the coordinator handed out last (cur), sent with from curFrom on, and the one before
	// (prev), still sent until then and accepted while late units arrive. See SetMediaKey.
	cur, prev        mediaKey
	curFrom          time.Time
	signKey          ed25519.PrivateKey         // this node's signing key for the call, see SetSigningKey
	signerCheck      SignerCheck                // judges the keys a coordinator names (CALL-SIGN-1), nil: taken as named
	requireSigned    bool                       // a stage call: only units that verify against an announced key are played
	stageJudge       atomic.Pointer[StageJudge] // who may speak (stage.md §6.2); nil: everybody
	stageDropped     atomic.Uint64
	voiceManifest    *tree.TreeManifest
	inCall           map[types.PeerID]bool // every peer the voice tree names, built with it
	upstreamOverride types.PeerID
	adopted          map[types.PeerID]bool
	watchingStreams  map[string]bool
	refStreams       map[string]bool // streams whose broadcaster answers ref_invalidate
	refWindows       map[string]int  // stream -> the frames its encoder can leave out
	refBehind        map[string]bool // streams this node gets through a relay
	videoSeq         map[string]*atomic.Uint32
	streamAudioSeq   map[string]*atomic.Uint32
	lastDelivered    map[sourceKey]uint32
	missing          map[sourceKey]map[uint32]*gapGroup // seqs skipped over, waiting out the reorder window
	lastForward      map[string]time.Time               // stream -> last time we sent anything to its children
	lastFromFeeder   map[linkKey]time.Time              // (stream, feeder) -> last frame received from it
	watchSince       map[linkKey]time.Time              // (stream, feeder) -> first time we waited on it
	nackAsked        map[ringKey]nackAsk                // (stream, seq) -> when we asked upstream
	rtt              map[string]time.Duration           // stream -> smoothed time a NACK takes to be answered
	keyWanted        map[string]time.Time               // stream -> when we asked for a keyframe that has not come yet
	streamStats      map[string]*StreamCounters
	// forgotten marks a stream ForgetStream dropped: its book must not come back when an in-flight
	// unit (which read watching before the drop) writes its counters after. sink absorbs such writes.
	forgotten map[string]bool
	// forgottenOrder is what forgotten holds, oldest first: it is kept to the newest maxForgotten.
	forgottenOrder []string
	sink           StreamCounters
	feeders        map[string]feederState         // stream -> the peer the tree feeds us from, see fromFeeder
	resend         map[types.PeerID]*resendBudget // child -> what it may still pull from the ring

	// temporal layers, see layers.go
	filters    map[linkKey]*childFilter // (stream, child) -> the layers it gets
	layerTop   map[string]layerTop      // stream -> the highest layer step seen lately
	caps       map[sourceKey]*capTrack  // the caps a stream came here with
	renum      map[sourceKey]*capTrack  // ... and how its delivered units are renumbered
	lastLayer  map[sourceKey]unitLayer  // the layer of the newest unit delivered
	layerCount map[string]*[2]uint16    // local stream -> packets of layer 0, and of layers 0-1, sent
	gates      map[sourceKey]*wholeGate // what waits to go to the webview, see wholegate.go

	audioSeq atomic.Uint32
	dedup    *dedupTable
	reasm    *reassembler
	ring     *fragRing
	fecTx    *rsSender
	parity   map[string]*paritySeen // what parities told of the streams that come with them (nackwait.go)
	fecRx    *rsReceiver
	rx       rxMeters // what the path of each watched stream does, for the broadcaster's rate
	repeat   audioRepeat
	// floorSrc reports the datagram floor of the transport (nil: the v1 DatagramBudget). Media seals
	// fragments to fit it: a v2 path carries at most 1232 bytes, a noise3 one less, not the 1242 of
	// the v1 QUIC budget.
	floorSrc transport.DatagramFloor
	// beforeRx, when set, runs just before a watched video unit is metered: the window an in-flight
	// unit races an unwatch or ForgetStream with. Tests set it to pin that window; nil in production.
	beforeRx func(streamID string)

	// OnVideoNack fires shortly after a watched stream has a gap; the call layer sends the NACK
	// to the stream's parent, which resends from its ring.
	OnVideoNack func(streamID string, lost []NackEntry)
	// OnVideoLoss fires when a gap outlives the reorder window despite NACKs; the call layer turns
	// it into a keyframe request.
	OnVideoLoss func(streamID string, broadcaster types.PeerID)
	// OnRefInvalidate asks for pictures after afterTS of a stream to be coded again without those
	// lost; seenTS is the newest picture anything arrived of. It is called on its own goroutine.
	OnRefInvalidate func(streamID string, afterTS, seenTS uint32)

	audioDelivered, videoDelivered, relayed, duplicates, decryptFailures, malformed, incomplete atomic.Uint64
	forged                                                                                      atomic.Uint64 // opened, but not signed by the member it names
	signerMismatch                                                                              atomic.Uint64 // keys named by a coordinator that the member did not announce
	outsiders                                                                                   atomic.Uint64 // media from a peer outside the call, dropped
	retransmitted, nacked, recovered                                                            atomic.Uint64

	// Per-packet problems (garbage from a peer, failed decryption, lost units) are logged through
	// lim, one line per peer or stream and reason every few seconds.
	log *slog.Logger
	lim *calllog.Limiter

	stop chan struct{}
	once sync.Once
}

// NewMediaDispatcher initializes a dispatcher; sender may be nil for offline tests.
func NewMediaDispatcher(selfID types.PeerID, sender FrameSender, consumer LocalMediaConsumer, engine *tree.StreamTreeEngine) *MediaDispatcher {
	d := &MediaDispatcher{
		selfID:          selfID,
		consumer:        consumer,
		streamEngine:    engine,
		adopted:         make(map[types.PeerID]bool),
		watchingStreams: make(map[string]bool),
		videoSeq:        make(map[string]*atomic.Uint32),
		streamAudioSeq:  make(map[string]*atomic.Uint32),
		lastDelivered:   make(map[sourceKey]uint32),
		missing:         make(map[sourceKey]map[uint32]*gapGroup),
		lastForward:     make(map[string]time.Time),
		lastFromFeeder:  make(map[linkKey]time.Time),
		watchSince:      make(map[linkKey]time.Time),
		nackAsked:       make(map[ringKey]nackAsk),
		rtt:             make(map[string]time.Duration),
		keyWanted:       make(map[string]time.Time),
		streamStats:     make(map[string]*StreamCounters),
		forgotten:       make(map[string]bool),
		log:             slog.Default().With("component", "call-media"),
		lim:             calllog.New(calllog.Every),
		dedup:           newDedupTable(),
		reasm:           newReassembler(),
		ring:            newFragRing(),
		fecTx:           newRSSender(),
		fecRx:           newRSReceiver(),
		stop:            make(chan struct{}),
	}
	if sender != nil {
		d.outbox = NewOutbox(sender)
		if f, ok := sender.(transport.DatagramFloor); ok {
			d.floorSrc = f
		}
	}
	d.reasm.onWhole = d.arrival.whole
	go d.housekeeping()
	return d
}

// datagramFloor is the floor the transport reports now, 0 when it reports none.
func (d *MediaDispatcher) datagramFloor() int {
	if d.floorSrc == nil {
		return 0
	}
	return d.floorSrc.DatagramFloor()
}

// Outbox exposes the per-peer sender so signaling shares the same non-blocking queues.
func (d *MediaDispatcher) Outbox() *Outbox { return d.outbox }

// Close stops background work and peer workers.
func (d *MediaDispatcher) Close() {
	d.once.Do(func() {
		close(d.stop)
		if d.outbox != nil {
			d.outbox.Close()
		}
	})
}

// SetRoomKey sets the E2EE key for room media. Media is never sent or accepted without it.
func (d *MediaDispatcher) SetRoomKey(key []byte) error {
	if len(key) != keyLen {
		return ErrBadKey
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.roomKey = append([]byte(nil), key...)
	return nil
}

// MediaKeySwitch is how long after a new media key arrives this node starts sending with it: the
// others get theirs at about the same time, and until then they could not open it.
const MediaKeySwitch = 2 * time.Second

// RoomKeyGrace is how long after the first media key a unit under the room key (epoch 0, which every
// invite holder can derive) is still opened: the coordinator holds the switch for at most kxWait
// (10 s) while members confirm, and a member switches MediaKeySwitch after its key arrives.
const RoomKeyGrace = 11 * time.Second

// mediaKey is a key units may be sealed with. A key handed out to members that all sign names
// each one's signing key for the call: every unit under it ends with its sender's signature, so a
// member, who can seal under the key as well as anybody, still cannot pass a unit off as another's.
type mediaKey struct {
	key     []byte
	signers map[types.PeerID]ed25519.PublicKey // nil: units under this key are not signed; else the keys that passed the check
	// raw is the list as the coordinator named it and wrong the members whose entry the check refused (CALL-SIGN-1): the
	// check runs again over raw when a member announces a key, so the order of the announcement and the key does not matter.
	raw   map[types.PeerID]ed25519.PublicKey
	wrong map[types.PeerID]struct{}
}

// SetSigningKey sets this node's Ed25519 key for the call; it signs every unit sent under a key
// whose members all sign.
func (d *MediaDispatcher) SetSigningKey(priv ed25519.PrivateKey) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.signKey = priv
}

// SetMediaKey takes the call's new media key, handed out by the coordinator when the members
// changed: it is accepted at once and sent with after MediaKeySwitch. Whoever left never gets it,
// so what is said from then on is closed to them although they hold the invite. signers, when not
// nil, are the signing keys of every member the key went to: units under it must carry their
// sender's signature.
func (d *MediaDispatcher) SetMediaKey(key []byte, signers map[types.PeerID]ed25519.PublicKey, now time.Time) error {
	if len(key) != keyLen {
		return ErrBadKey
	}
	var raw map[types.PeerID]ed25519.PublicKey
	if signers != nil {
		raw = make(map[types.PeerID]ed25519.PublicKey, len(signers))
		for id, pub := range signers {
			if len(pub) == ed25519.PublicKeySize {
				raw[id] = append(ed25519.PublicKey(nil), pub...)
			}
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.prev = d.sendKeyLocked(now)
	if d.roomKeyUntil.IsZero() {
		d.roomKeyUntil = now.Add(RoomKeyGrace) // counted from the first key: a later one does not reopen it
	}
	d.cur = mediaKey{key: append([]byte(nil), key...), raw: raw}
	d.resolveLocked(&d.cur)
	d.curFrom = now.Add(MediaKeySwitch)
	return nil
}

// SignerVerdict is what the receiver's own record says of a signing key a coordinator named for a member.
type SignerVerdict int

const (
	// SignerUnknown: the member announced no signing key (an older node, or its announcement is late).
	SignerUnknown SignerVerdict = iota
	// SignerMatch: the member announced exactly this key.
	SignerMatch
	// SignerWrong: the member announced another key; the coordinator's entry is not its own.
	SignerWrong
)

// SignerCheck judges the signing key a coordinator named for a member against what the member announced itself
// (CALL-SIGN-1). A key that is wrong is never trusted; one that is unknown is trusted only outside a stage call.
type SignerCheck func(peer types.PeerID, claimed ed25519.PublicKey) SignerVerdict

// SetSignerCheck sets the check every named signing key passes before it is trusted (nil: keys are taken as named).
func (d *MediaDispatcher) SetSignerCheck(f SignerCheck) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.signerCheck = f
	d.recheckLocked()
}

// RecheckSigners runs the check again over the keys named so far: a member's announcement may have come after the key.
func (d *MediaDispatcher) RecheckSigners() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.recheckLocked()
}

// StageJudge says whether the unit of a broadcaster may be played in a call that is in stage (stage.md §6.2): true for a
// speaker, a host and every broadcaster while the call is open.
type StageJudge func(broadcaster types.PeerID) bool

// SetStageJudge sets the receiver's judge of who may speak (nil: everybody, as in an ordinary call). It is asked for every
// unit of every kind before the unit is reassembled or opened.
func (d *MediaDispatcher) SetStageJudge(j StageJudge) {
	if j == nil {
		d.stageJudge.Store(nil)
		return
	}
	d.stageJudge.Store(&j)
}

// stageDenies reports whether the stage judge does not let the broadcaster of a unit speak. It reads only the clear header: it is
// asked before the unit is reassembled, opened or checked, so that a listener's flood costs a comparison and no memory.
func (d *MediaDispatcher) stageDenies(p *MediaPacket) bool {
	j := d.stageJudge.Load()
	if j == nil || (*j)(p.Broadcaster) {
		return false
	}
	d.stageDropped.Add(1)
	return true
}

// SetRequireSigned makes the dispatcher play only units that open under a key with signers and verify against a key the
// member announced: the room key, the key before the newest and a key without signers give no voice (a stage call).
func (d *MediaDispatcher) SetRequireSigned(on bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.requireSigned = on
	d.recheckLocked()
}

// resolveLocked is the keys of a coordinator's list that pass the check. wrong is updated, and the mismatches that are new
// are counted once (a lie is one mismatch, however many units follow it).
func (d *MediaDispatcher) resolveLocked(k *mediaKey) {
	if k.raw == nil {
		k.signers = nil
		return
	}
	eff := make(map[types.PeerID]ed25519.PublicKey, len(k.raw))
	for id, pub := range k.raw {
		v := SignerMatch
		if d.signerCheck != nil {
			v = d.signerCheck(id, pub)
		}
		switch {
		case v == SignerMatch, v == SignerUnknown && !d.requireSigned:
			eff[id] = pub
		case v == SignerWrong:
			if k.wrong == nil {
				k.wrong = make(map[types.PeerID]struct{})
			}
			if _, seen := k.wrong[id]; !seen {
				k.wrong[id] = struct{}{}
				d.signerMismatch.Add(1)
				d.lim.Log(d.log, slog.LevelWarn, "signer:"+id.String(), "The coordinator named a signing key the member did not announce",
					"member", calllog.Peer(id))
			}
		}
	}
	k.signers = eff
}

func (d *MediaDispatcher) recheckLocked() {
	d.resolveLocked(&d.cur)
	d.resolveLocked(&d.prev)
}

// PostponeMediaKeySwitch keeps units on the key before the newest one: a member has not confirmed
// the new key yet, and what goes out must stay openable by it.
func (d *MediaDispatcher) PostponeMediaKeySwitch(now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cur.key != nil {
		d.curFrom = now.Add(MediaKeySwitch)
	}
}

// ReleaseMediaKeySwitch lets units go out with the newest key now: every member confirmed it.
func (d *MediaDispatcher) ReleaseMediaKeySwitch(now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cur.key != nil && d.curFrom.After(now) {
		d.curFrom = now
	}
}

// SendKeyID names the key units go out with now by the first bytes of its hash, for the logs and
// tests (it says nothing of the key).
func (d *MediaDispatcher) SendKeyID() string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	k := d.sendKeyLocked(time.Now())
	if k.key == nil {
		return ""
	}
	h := sha256.Sum256(k.key)
	return hex.EncodeToString(h[:4])
}

// SignsUnits reports whether units go out signed now, for the logs and tests.
func (d *MediaDispatcher) SignsUnits() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.sendKeyLocked(time.Now()).signers != nil && d.signKey != nil
}

// sendKeyLocked is the key units go out with now.
func (d *MediaDispatcher) sendKeyLocked(now time.Time) mediaKey {
	if d.cur.key != nil && !now.Before(d.curFrom) {
		return d.cur
	}
	if d.prev.key != nil {
		return d.prev
	}
	return mediaKey{key: d.roomKey}
}

// openKeysLocked are the keys a unit may be sealed with, the likeliest first. The room key is among
// them only until RoomKeyGrace after the first media key (SEC-CALL-2): every invite holder can derive
// it, a member that left as well.
func (d *MediaDispatcher) openKeysLocked(now time.Time) []mediaKey {
	out := make([]mediaKey, 0, 3)
	roomKeyDone := !d.roomKeyUntil.IsZero() && now.After(d.roomKeyUntil)
	for _, k := range []mediaKey{d.cur, d.prev, {key: d.roomKey}} {
		if k.key == nil || (roomKeyDone && string(k.key) == string(d.roomKey)) {
			continue
		}
		dup := false
		for _, o := range out {
			if string(o.key) == string(k.key) {
				dup = true
			}
		}
		if !dup {
			out = append(out, k)
		}
	}
	return out
}

// SetVoiceManifest updates the Voice Backbone Tree topology and resets temporary failover links.
func (d *MediaDispatcher) SetVoiceManifest(manifest *tree.TreeManifest) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.voiceManifest = manifest
	d.upstreamOverride = types.PeerID{}
	d.adopted = make(map[types.PeerID]bool)
	d.inCall = callPeers(manifest)
}

// callPeers is every peer a voice tree names: its coordinator and standbys, the members it places
// and their primary and standby parents, and every link of its children map.
func callPeers(m *tree.TreeManifest) map[types.PeerID]bool {
	if m == nil {
		return nil
	}
	out := map[types.PeerID]bool{m.Coordinator: true}
	for _, s := range m.StandbyCoordinators {
		out[s] = true
	}
	for id, a := range m.ParentMap {
		out[id], out[a.PrimaryParent], out[a.StandbyParent] = true, true, true
	}
	for id, kids := range m.ChildrenMap {
		out[id] = true
		for _, k := range kids {
			out[k] = true
		}
	}
	delete(out, types.PeerID{})
	return out
}

// UseStandbyParent routes voice through the standby parent until the next manifest arrives.
func (d *MediaDispatcher) UseStandbyParent(parent types.PeerID) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.upstreamOverride = parent
}

// Adopt temporarily feeds a child whose primary parent died.
func (d *MediaDispatcher) Adopt(child types.PeerID) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.adopted[child] = true
}

// SetStreamWatching toggles whether this node decodes video for a stream.
func (d *MediaDispatcher) SetStreamWatching(streamID string, watching bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if watching {
		d.watchingStreams[streamID] = true
		d.unforgetLocked(streamID) // a stream watched again is live again
	} else {
		delete(d.watchingStreams, streamID)
		d.dropGatesLocked(func(k sourceKey) bool { return k.streamID == streamID })
		d.rx.drop(streamID)
		d.arrival.drop(streamID)
	}
}

// IsWatchingStream checks if this node is watching a stream.
func (d *MediaDispatcher) IsWatchingStream(streamID string) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.watchingStreams[streamID]
}

// voiceNeighborsLocked returns every tree link of this node: children, adopted children and upstream.
func (d *MediaDispatcher) voiceNeighborsLocked() []types.PeerID {
	m := d.voiceManifest
	if m == nil {
		return nil
	}
	out := make([]types.PeerID, 0, len(m.ChildrenMap[d.selfID])+len(d.adopted)+1)
	out = append(out, m.ChildrenMap[d.selfID]...)
	for c := range d.adopted {
		out = append(out, c)
	}
	up := d.upstreamOverride
	if up == (types.PeerID{}) {
		if ass, ok := m.ParentMap[d.selfID]; ok {
			up = ass.PrimaryParent
		}
	}
	if up != (types.PeerID{}) && up != d.selfID {
		out = append(out, up)
	}
	return out
}

// VoiceNeighbors is the flooding set for room-wide signaling.
func (d *MediaDispatcher) VoiceNeighbors() []types.PeerID {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.voiceNeighborsLocked()
}

// ProcessIncomingAudio handles a voice fragment: deliver locally once, flood to every other tree link.
func (d *MediaDispatcher) ProcessIncomingAudio(rawBytes []byte, fromPeer types.PeerID) error {
	p, err := Decode(rawBytes)
	if err != nil || p.Kind != FrameAudio || p.StreamID != voiceStreamID {
		d.malformed.Add(1)
		d.logMalformed("audio", fromPeer, p, err)
		return err
	}
	if p.Broadcaster == d.selfID {
		return nil // our own audio echoed back through a failover link
	}
	if !d.fromCall(fromPeer, p.Broadcaster) {
		d.outsiders.Add(1)
		return nil
	}
	if d.stageDenies(p) {
		return nil
	}
	now := time.Now()
	if d.dedup.seen(p) {
		d.duplicates.Add(1)
		return nil
	}
	plain, raws, ok := d.authenticate(p, rawBytes, true, now)
	if !ok {
		return nil
	}

	d.mu.RLock()
	neighbors := d.voiceNeighborsLocked()
	d.mu.RUnlock()
	src := sourceKey{p.Kind, p.Broadcaster, p.StreamID}
	for _, n := range neighbors {
		if n != fromPeer && n != p.Broadcaster {
			d.relayed.Add(1)
			d.sendAudio(n, src, transport.MediaAudio, raws, now)
		}
	}

	d.consume(p, plain, unitLayer{cap: capAll})
	return nil
}

// ProcessIncomingVideo handles a stream fragment: forward to downstream subscribers, deliver if watching.
func (d *MediaDispatcher) ProcessIncomingVideo(rawBytes []byte, fromPeer types.PeerID) error {
	return d.processVideo(rawBytes, fromPeer, false)
}

// processVideo is ProcessIncomingVideo for a fragment that came from fromPeer, or that was rebuilt
// here from FEC parity and fragments that came from it.
func (d *MediaDispatcher) processVideo(rawBytes []byte, fromPeer types.PeerID, rebuilt bool) error {
	p, err := Decode(rawBytes)
	if err != nil || (p.Kind != FrameVideo && p.Kind != FramePulse && p.Kind != FrameStreamAudio && p.Kind != FrameVideoRS) {
		d.malformed.Add(1)
		d.logMalformed("video", fromPeer, p, err)
		return err
	}
	now := time.Now()
	d.mu.Lock()
	if !d.forgotten[p.StreamID] {
		d.lastFromFeeder[linkKey{p.StreamID, fromPeer}] = now
	}
	d.mu.Unlock()
	if p.Kind == FramePulse || p.Broadcaster == d.selfID {
		return nil
	}
	if !d.fromCall(fromPeer, p.Broadcaster) {
		d.outsiders.Add(1)
		return nil
	}
	if d.stageDenies(p) {
		return nil // every kind of unit of a listener: the picture, the sound of a stream, the parity (stage.md §6.2 item 1)
	}
	if p.Kind == FrameVideoRS {
		// a parity cannot be authenticated by itself: it is taken only from the stream's feeder,
		// as no other member's must shadow the real one (the first copy of a parity is the one
		// kept) or rebuild a fragment in its name
		if !d.fromFeeder(p.StreamID, fromPeer, now) || !d.currentFeeder(p.StreamID, fromPeer) || !d.broadcasts(p.StreamID, p.Broadcaster) {
			d.outsiders.Add(1)
			return nil
		}
		return d.processParity(p, rawBytes, fromPeer, now)
	}
	dup := d.dedup.seen(p)
	if p.Kind == FrameVideo && !rebuilt && d.IsWatchingStream(p.StreamID) {
		d.arrival.arrived(p, len(rawBytes), dup, now)
	}
	if dup {
		d.duplicates.Add(1)
		return nil
	}
	rawBytes = withoutHopCap(rawBytes) // the cap is the hop's word to us: we relay what was sealed
	if !d.fromFeeder(p.StreamID, fromPeer, now) {
		d.outsiders.Add(1)
		return nil
	}
	watching := d.IsWatchingStream(p.StreamID)
	plain, raws, ok := d.authenticateUnit(p, rawBytes, watching || p.Kind == FrameStreamAudio, rebuilt, now)
	if !ok {
		// a fragment of a unit not whole yet counts for its block too
		if p.Kind == FrameVideo && !rebuilt && d.broadcasts(p.StreamID, p.Broadcaster) {
			d.recoverFragments(p.StreamID, d.fecRx.fragment(p, now))
		}
		return nil
	}
	lay := unitLayer{cap: capAll}
	if p.Kind == FrameVideo {
		lay = layerOf(p.Seq, plain)
		d.mu.Lock()
		lay.cap = d.arrivedCapLocked(p, lay, rebuilt)
		d.noteLayerLocked(p.StreamID, p.Broadcaster, lay, now)
		d.mu.Unlock()
	}

	if d.streamEngine != nil {
		forwarded := false
		for _, child := range d.streamEngine.GetDownstream(p.StreamID, d.selfID) {
			if child != fromPeer && child != p.Broadcaster {
				if p.Kind == FrameStreamAudio {
					// sound rides the audio lane: a gap in it is heard, a late video frame is not
					d.relayed.Add(uint64(len(raws)))
					d.sendAudio(child, sourceKey{p.Kind, p.Broadcaster, p.StreamID}, transport.MediaVideo, raws, now)
				} else {
					d.sendVideo(child, p.StreamID, lay, raws)
				}
				forwarded = true
			}
		}
		if forwarded {
			if p.Kind == FrameVideo {
				for i, raw := range raws {
					d.ring.put(p.StreamID, p.Seq, uint8(i), p.FragCount, raw, lay.ring(), now)
				}
			}
			d.markForwarded(p.StreamID, now)
		}
	}

	if watching {
		if p.Kind == FrameVideo {
			space, pos := lay.space(p.Seq, plain)
			if d.beforeRx != nil {
				d.beforeRx(p.StreamID)
			}
			// "watching" was read a while ago. The meter is dropped under d.mu, so holding it for
			// reading while the unit is counted means a dropped meter stays dropped.
			d.mu.RLock()
			if d.watchingStreams[p.StreamID] {
				for _, raw := range raws {
					d.rx.add(p, len(raw), now, space, pos)
				}
			}
			d.mu.RUnlock()
		}
		// a unit of a layer this node does not get (rebuilt from a parity that covered it as
		// the cap changed) would have no place in the numbering its webview sees
		if lay.class() <= lay.cap {
			d.consume(p, plain, lay)
		}
	}
	if p.Kind == FrameVideo {
		for _, raw := range raws {
			if f, err := Decode(raw); err == nil {
				d.recoverFragments(p.StreamID, d.fecRx.fragment(f, now))
			}
		}
	}
	return nil
}

// sendVideo sends a video unit's fragments to a child: those of a frame the child's cap leaves
// out not at all, and to a child that reads it, with the cap they go with.
func (d *MediaDispatcher) sendVideo(child types.PeerID, streamID string, lay unitLayer, raws [][]byte) {
	hop := uint8(0)
	if lay.marked {
		d.mu.Lock()
		f := d.filters[linkKey{streamID, child}]
		if f.active() {
			send, c := f.decide(lay)
			if !send {
				d.mu.Unlock()
				return
			}
			hop = c + 1
		}
		d.mu.Unlock()
	}
	d.relayed.Add(uint64(len(raws)))
	vc, frame := lay.videoClass(), frameKey(streamID, lay)
	for _, raw := range raws {
		if hop != 0 {
			raw = withHopCap(raw, hop-1)
		}
		d.outbox.SendVideo(child, vc, frame, transport.MediaVideo, raw)
	}
}

// processParity takes a FEC parity: it is relayed as it came, since it cannot be authenticated by
// itself; what it rebuilds is checked like any other fragment.
func (d *MediaDispatcher) processParity(p *MediaPacket, rawBytes []byte, fromPeer types.PeerID, now time.Time) error {
	if !d.dedup.acceptFragment(p, now) {
		d.duplicates.Add(1)
		return nil
	}
	if d.streamEngine != nil {
		forwarded := false
		class := parityClass(p)
		for _, child := range d.streamEngine.GetDownstream(p.StreamID, d.selfID) {
			if child != fromPeer && child != p.Broadcaster && d.parityFor(child, p.StreamID, class) {
				d.relayed.Add(1)
				d.outbox.SendVideo(child, parityVideoClass(class), 0, transport.MediaVideo, rawBytes)
				forwarded = true
			}
		}
		if forwarded {
			d.markForwarded(p.StreamID, now)
		}
	}
	rebuilt, err := d.fecRx.parity(p, fromPeer, now)
	if err != nil {
		d.malformed.Add(1)
		d.logMalformed("fec", fromPeer, nil, err)
		return nil
	}
	d.recoverFragments(p.StreamID, rebuilt)
	d.noteParity(p, now)
	return nil
}

// recoverFragments takes in fragments rebuilt from FEC parity as if they had come from the peer
// that sent the parity: they are checked against the feeder again, and forwarded to children and
// delivered like any other once their unit authenticated. A rebuilt fragment never takes the
// place of one that came, and a unit it does not authenticate with waits for the real one.
func (d *MediaDispatcher) recoverFragments(streamID string, rebuilt []fecRebuilt) {
	if len(rebuilt) == 0 {
		return
	}
	d.recovered.Add(uint64(len(rebuilt)))
	d.mu.Lock()
	d.streamLocked(streamID).Recovered += uint64(len(rebuilt))
	d.mu.Unlock()
	for _, f := range rebuilt {
		_ = d.processVideo(f.raw, f.from, true)
	}
}

// currentFeeder reports whether from is the peer the stream's tree feeds this node from now (not
// the one before it, which fromFeeder still takes units from for a moment). With no tree for the
// stream known here, any member of the call is.
func (d *MediaDispatcher) currentFeeder(streamID string, from types.PeerID) bool {
	if d.streamEngine == nil {
		return true
	}
	up, ok := d.streamEngine.GetUpstream(streamID, d.selfID)
	return !ok || up == from
}

// authenticate gathers the fragments of a unit and opens it with the keys it may be sealed with;
// under a key whose members sign, with verify it also checks the sender's signature. Only a unit
// that passes is taken: it is marked in the replay window, relayed and played; anything else
// (forged, tampered, under a key we do not hold) is dropped right here, without a mark that would
// shadow the real unit. It returns the plaintext and the unit's wire fragments.
//
// Sound is verified on every hop (50 units a second per speaker cost nothing); video only where it
// is watched, as a signature check costs ~60 us and a 4K stream carries thousands of units a second.
// A relay that only passes video on takes it from its feeder on the stream alone (fromFeeder), so
// no other member can slip a unit in ahead of the real one there.
func (d *MediaDispatcher) authenticate(p *MediaPacket, raw []byte, verify bool, now time.Time) ([]byte, [][]byte, bool) {
	return d.authenticateUnit(p, raw, verify, false, now)
}

// authenticateUnit is authenticate for a fragment that came (rebuilt false) or was rebuilt here
// from FEC parity. A unit completed with a rebuilt fragment that does not open is kept pending
// without it (reassembler.settle).
func (d *MediaDispatcher) authenticateUnit(p *MediaPacket, raw []byte, verify, rebuilt bool, now time.Time) (plain []byte, raws [][]byte, ok bool) {
	ct, raws, complete := d.reasm.add(p, raw, now, rebuilt)
	if !complete {
		return nil, nil, false
	}
	defer func() {
		if d.reasm.settle(p, ok) || (ok && rebuilt && p.FragCount == 1) {
			d.noteRepaired(p)
		}
	}()
	d.mu.RLock()
	keys := d.openKeysLocked(now)
	strict := d.requireSigned
	d.mu.RUnlock()

	var used mediaKey
	err := ErrBadKey
	for _, key := range keys {
		if plain, err = OpenUnit(p, ct, key.key); err == nil {
			used = key
			break
		}
	}
	if err == nil && strict && used.signers == nil {
		err = ErrBadUnitSignature // the room key, the key before the newest and a key without signers give no voice on a stage
		d.forged.Add(1)
		d.lim.Log(d.log, slog.LevelWarn, "unsigned:"+p.StreamID+":"+p.Broadcaster.String(),
			"Dropped media unit under a key without signers in a call that needs signatures", "stream", p.StreamID,
			"broadcaster", calllog.Peer(p.Broadcaster))
		return nil, nil, false
	}
	if err == nil && used.signers != nil {
		if verify {
			plain, err = VerifyUnitPayload(p, plain, used.signers[p.Broadcaster])
		} else if len(plain) >= UnitSigLen {
			plain = plain[:len(plain)-UnitSigLen]
		} else {
			err = ErrBadUnitSignature
		}
		if err != nil {
			d.forged.Add(1) // a member sealed it, but not the one it names
			d.lim.Log(d.log, slog.LevelWarn, "forged:"+p.StreamID+":"+p.Broadcaster.String(),
				"Dropped media unit not signed by the member it names", "stream", p.StreamID, "kind", kindName(p.Kind),
				"broadcaster", calllog.Peer(p.Broadcaster), "forged_total", d.forged.Load())
			return nil, nil, false
		}
	}
	if err != nil {
		d.decryptFailures.Add(1) // tampered, wrong key, or forged header: never relay or play it
		d.lim.Log(d.log, slog.LevelWarn, "decrypt:"+p.StreamID+":"+p.Broadcaster.String(),
			"Dropped media unit that failed to decrypt", "stream", p.StreamID, "kind", kindName(p.Kind),
			"broadcaster", calllog.Peer(p.Broadcaster), "failures_total", d.decryptFailures.Load(), "err", err)
		return nil, nil, false
	}
	if !d.dedup.mark(p, now) {
		d.duplicates.Add(1) // a copy that went the other way was faster
		d.reasm.settle(p, true)
		return nil, nil, false
	}
	return plain, raws, true
}

// consume hands an authenticated unit to the local consumer.
func (d *MediaDispatcher) consume(p *MediaPacket, plain []byte, lay unitLayer) {
	if d.consumer == nil {
		return
	}
	unit := *p
	unit.FragIdx, unit.FragCount, unit.Payload = 0, 1, plain

	if p.Kind == FrameAudio {
		d.audioDelivered.Add(1)
		d.consumer.OnLocalAudio(&unit)
		return
	}
	if p.Kind == FrameStreamAudio {
		// it rides the stream tree, so it reaches the consumer the way video does; the consumer
		// tells the two apart by Kind. No loss tracking: lost sound is not worth a keyframe.
		d.audioDelivered.Add(1)
		d.mu.Lock()
		d.streamLocked(p.StreamID).SoundDelivered++
		d.mu.Unlock()
		d.consumer.OnLocalVideo(&unit)
		return
	}
	d.videoDelivered.Add(1)
	if rtpKeyframeEnd(plain) {
		d.mu.Lock()
		delete(d.keyWanted, p.StreamID) // the keyframe we waited for, or one asked for by someone else
		d.mu.Unlock()
	}
	d.trackVideoGap(&unit, lay)
	if lay.marked {
		d.throughGate(unit, lay)
		return
	}
	d.consumer.OnLocalVideo(&unit)
}

// KeyframePending is how long a keyframe this node asked for may take before it asks again. The
// answer is a frame many times the usual size, and the browser behind a frozen picture asks for
// one with every frame it cannot decode; asking again while one is on its way only made the
// broadcaster pour more of them into a link that was already losing packets.
const KeyframePending = 1500 * time.Millisecond

// WantKeyframe reports whether a keyframe request for a stream should go out now, and if so
// records it: not while the last one has neither been answered nor timed out.
func (d *MediaDispatcher) WantKeyframe(streamID string) bool {
	now := time.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.forgotten[streamID] {
		return false // nothing is left to send one
	}
	if at, ok := d.keyWanted[streamID]; ok && now.Sub(at) < KeyframePending {
		return false
	}
	d.keyWanted[streamID] = now
	return true
}

// A sequence gap only counts as loss if the skipped units are still missing a while later.
// Datagrams arrive out of order all the time, and every false alarm used to cost the broadcaster
// a full IDR frame, whose size then starved the frames after it into mush. The while is
// reorderWindow until a NACK has been answered, then grows with the time NACKs take: on a path
// with a long round trip the resent units used to come just after the wait had given up on them.
const (
	reorderWindow = 200 * time.Millisecond
	maxLossWait   = 900 * time.Millisecond // within retransmitWindow and reassemblyTimeout
	maxNackRetry  = 400 * time.Millisecond
	maxTrackedGap = 64
)

// lossTimingLocked is how long a stream's gaps wait before they count as lost, and how long
// before a NACK is repeated; d.mu must be held.
func (d *MediaDispatcher) lossTimingLocked(streamID string) (wait, retry time.Duration) {
	wait, retry = reorderWindow, nackRetry
	if rtt, ok := d.rtt[streamID]; ok {
		wait = min(max(2*rtt+80*time.Millisecond, reorderWindow), maxLossWait)
		retry = min(max(rtt*6/5+30*time.Millisecond, nackRetry), maxNackRetry)
	}
	if d.parity[streamID].active(time.Now()) {
		// the first NACK may go that much later (nackwait.go)
		wait = min(wait+parityHold-nackDelay, maxLossWait)
	}
	return wait, retry
}

// sampleRTTLocked folds in the time one NACK took to be answered; d.mu must be held.
func (d *MediaDispatcher) sampleRTTLocked(streamID string, sample time.Duration) {
	sample = min(sample, 2*time.Second)
	if old, ok := d.rtt[streamID]; ok {
		sample = (7*old + sample) / 8
	}
	d.rtt[streamID] = sample
}

func (d *MediaDispatcher) trackVideoGap(p *MediaPacket, lay unitLayer) {
	if bookWriteGate != nil {
		bookWriteGate(p.StreamID)
	}
	k := sourceKey{p.Kind, p.Broadcaster, p.StreamID}
	var gap []uint32
	lostNow := false
	d.mu.Lock()
	if d.forgotten[p.StreamID] {
		d.mu.Unlock()
		return
	}
	d.streamLocked(p.StreamID).Delivered++
	last, seen := d.lastDelivered[k]
	diff := int32(p.Seq - last)
	switch {
	case !seen:
		d.lastDelivered[k] = p.Seq
		d.noteDeliveredLocked(k, lay)
	case diff > 0:
		d.lastDelivered[k] = p.Seq
		upper := upperOnly(d.lastLayer[k], lay)
		// in a stream whose layers are cut, only some of the units skipped over were sent to us
		cands, expect := layerGap(last, d.lastLayer[k], p.Seq, lay)
		d.noteDeliveredLocked(k, lay)
		if len(cands) > maxTrackedGap {
			lostNow = true // too much at once to be reordering
			d.streamLocked(p.StreamID).LostUnits += uint64(diff - 1)
		} else if expect > 0 {
			m := d.missing[k]
			if m == nil {
				m = make(map[uint32]*gapGroup)
				d.missing[k] = m
			}
			g := &gapGroup{seqs: cands, expect: expect, upper: upper}
			for _, s := range cands {
				m[s] = g
				gap = append(gap, s)
			}
		}
	default:
		// a late unit filling a gap; a gap whose candidates came as many as it waited for is whole
		if m := d.missing[k]; m != nil {
			if g := m[p.Seq]; g != nil {
				delete(m, p.Seq)
				if g.got++; g.got >= g.expect {
					for _, s := range g.seqs {
						delete(m, s)
					}
				}
			}
		}
		rk := ringKey{p.StreamID, p.Seq}
		_, late := d.givenUp[rk]
		if late {
			delete(d.givenUp, rk)
			d.streamLocked(p.StreamID).Late++
		}
		if a, ok := d.nackAsked[rk]; ok {
			d.sampleRTTLocked(p.StreamID, time.Since(a.first))
			delete(d.nackAsked, rk)
			if !late {
				d.streamLocked(p.StreamID).NackRepaired++
			}
		}
	}
	wait, retry := d.lossTimingLocked(p.StreamID)
	parity := k.kind == FrameVideo && d.parity[p.StreamID].active(time.Now())
	// the gate of a stream that can recover sees to its base itself (refgate.go)
	recovers := lay.marked && d.refStreams[p.StreamID]
	d.mu.Unlock()

	if lostNow && !recovers {
		d.lim.Log(d.log, slog.LevelWarn, "gap:"+p.StreamID, "Video jumped too far ahead to recover, asking for a keyframe",
			"stream", p.StreamID, "broadcaster", calllog.Peer(p.Broadcaster), "missing_units", diff-1)
		d.reportVideoLoss(p.StreamID, p.Broadcaster)
	}
	if len(gap) == 0 {
		return
	}
	gapAt := time.Now()
	ask := func() { d.nackGap(k, gap, gapAt) }
	time.AfterFunc(nackDelay, ask)
	if parity {
		time.AfterFunc(parityHold, ask) // what no parity speaks of by then
	}
	for at := retry; at < wait; at += retry {
		time.AfterFunc(at, ask)
	}
	time.AfterFunc(wait, func() {
		still, base := false, false
		d.mu.Lock()
		if m := d.missing[k]; m != nil {
			for _, s := range gap {
				if g, ok := m[s]; ok {
					still = true
					base = base || !g.upper
					delete(m, s)
					if !d.forgotten[p.StreamID] {
						d.streamLocked(p.StreamID).LostUnits++
						d.giveUpLocked(ringKey{p.StreamID, s})
					}
				}
			}
			if len(m) == 0 {
				delete(d.missing, k)
			}
		}
		d.mu.Unlock()
		if still && base && !recovers { // a frame of an upper layer is left out instead (wholegate.go)
			d.lim.Log(d.log, slog.LevelWarn, "lost:"+p.StreamID, "Video units lost despite NACKs, asking for a keyframe",
				"stream", p.StreamID, "broadcaster", calllog.Peer(p.Broadcaster))
			d.reportVideoLoss(p.StreamID, p.Broadcaster)
		}
	})
}

func (d *MediaDispatcher) reportVideoLoss(streamID string, broadcaster types.PeerID) {
	select {
	case <-d.stop:
		return
	default:
	}
	d.mu.Lock()
	d.streamLocked(streamID).Lost++
	d.mu.Unlock()
	if d.OnVideoLoss != nil {
		d.OnVideoLoss(streamID, broadcaster)
	}
}

// noteDeliveredLocked keeps the layer of the newest unit delivered of a source; d.mu must be held.
func (d *MediaDispatcher) noteDeliveredLocked(k sourceKey, lay unitLayer) {
	if !lay.marked {
		delete(d.lastLayer, k)
		return
	}
	if d.lastLayer == nil {
		d.lastLayer = make(map[sourceKey]unitLayer)
	}
	d.lastLayer[k] = lay
}

// bookWriteGate, when set, runs just before a delivered video unit writes the book of its stream:
// the window an in-flight unit races ForgetStream with. Tests set it to pin that window; it is nil
// in production.
var bookWriteGate func(streamID string)

// SetBookWriteGate installs the hook above (nil clears it). Tests only.
func SetBookWriteGate(g func(streamID string)) { bookWriteGate = g }

// streamLocked returns the counters of a stream, creating them; d.mu must be held. A stream that
// was forgotten keeps no book: writes go to a sink and are dropped, so an in-flight unit cannot
// resurrect the book of a stream that ended (ForgetStream).
func (d *MediaDispatcher) streamLocked(streamID string) *StreamCounters {
	if d.forgotten[streamID] {
		return &d.sink
	}
	c := d.streamStats[streamID]
	if c == nil {
		c = &StreamCounters{}
		d.streamStats[streamID] = c
	}
	return c
}

// StreamStats returns the per-stream counters of this node, including its own broadcasts.
func (d *MediaDispatcher) StreamStats() map[string]StreamCounters {
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := make(map[string]StreamCounters, len(d.streamStats)+len(d.videoSeq))
	for id, c := range d.streamStats {
		out[id] = *c
	}
	for id, ctr := range d.videoSeq {
		c := out[id]
		c.UnitsSent = uint64(ctr.Load())
		out[id] = c
	}
	for id, ctr := range d.streamAudioSeq {
		c := out[id]
		c.SoundSent = uint64(ctr.Load())
		out[id] = c
	}
	return out
}

// logMalformed reports a fragment that could not be parsed or does not belong on this path; it
// usually means a peer runs an incompatible version or sends garbage.
func (d *MediaDispatcher) logMalformed(path string, from types.PeerID, p *MediaPacket, err error) {
	args := []any{"path", path, "from", calllog.Peer(from), "malformed_total", d.malformed.Load()}
	if err != nil {
		args = append(args, "err", err)
	} else if p != nil {
		args = append(args, "kind", kindName(p.Kind), "stream", p.StreamID)
	}
	d.lim.Log(d.log, slog.LevelWarn, "malformed:"+path+":"+from.String(), "Dropped malformed media fragment", args...)
}

// kindName names a frame kind in logs.
func kindName(k FrameKind) string {
	switch k {
	case FrameAudio:
		return "audio"
	case FrameVideo:
		return "video"
	case FramePulse:
		return "pulse"
	case FrameStreamAudio:
		return "streamaudio"
	case FrameVideoRS:
		return "fec"
	}
	return "unknown"
}

// VideoPressure reports how much video the outbox has dropped so far and its deepest queue now;
// the call layer turns it into a send bitrate for the local encoder.
func (d *MediaDispatcher) VideoPressure() (dropped uint64, backlog int) {
	if d.outbox == nil {
		return 0, 0
	}
	return d.outbox.Stats().Dropped[ClassVideo], d.outbox.VideoBacklog()
}

// VideoQueueDelay is the age of the oldest video packet in the send queue, for the rate regulator: the
// delay the queue adds, in time.
func (d *MediaDispatcher) VideoQueueDelay() time.Duration {
	if d.outbox == nil {
		return 0
	}
	return d.outbox.VideoQueueDelay()
}

// VideoQueueDelayFor is the send queue's delay common to all of peers (Outbox.VideoQueueDelayFor).
func (d *MediaDispatcher) VideoQueueDelayFor(peers []types.PeerID) time.Duration {
	if d.outbox == nil {
		return 0
	}
	return d.outbox.VideoQueueDelayFor(peers)
}

// BroadcastLocalAudio sends local microphone audio to every voice tree link.
func (d *MediaDispatcher) BroadcastLocalAudio(opusBytes []byte) error {
	frags, err := d.seal(FrameAudio, voiceStreamID, d.audioSeq.Add(1), opusBytes, 0)
	if err != nil {
		return err
	}
	src, now := sourceKey{FrameAudio, d.selfID, voiceStreamID}, time.Now()
	for _, n := range d.VoiceNeighbors() {
		d.sendAudio(n, src, transport.MediaAudio, frags, now)
	}
	return nil
}

// BroadcastLocalVideo sends a screen/webcam unit to the first hop of the stream tree.
func (d *MediaDispatcher) BroadcastLocalVideo(streamID string, videoBytes []byte) error {
	d.mu.Lock()
	if d.forgotten[streamID] {
		d.mu.Unlock()
		return nil // a frame that was on its way when the stream stopped
	}
	ctr := d.videoSeq[streamID]
	if ctr == nil {
		ctr = &atomic.Uint32{}
		d.videoSeq[streamID] = ctr
	}
	d.mu.Unlock()

	d.localVideoBytes.Add(uint64(len(videoBytes)))
	seq := ctr.Add(1)
	videoBytes, lay := d.countLayers(streamID, seq, videoBytes)
	frags, err := d.seal(FrameVideo, streamID, seq, videoBytes, fecReserve)
	if err != nil {
		return err
	}
	if d.streamEngine == nil {
		return nil
	}
	now := time.Now()
	d.mu.Lock()
	d.noteLayerLocked(streamID, d.selfID, lay, now)
	d.mu.Unlock()
	subs := d.streamEngine.GetDownstream(streamID, d.selfID)
	if len(subs) == 0 {
		return nil
	}
	for i, f := range frags {
		d.ring.put(streamID, seq, uint8(i), uint8(len(frags)), f, lay.ring(), now)
	}
	for _, sub := range subs {
		d.sendVideo(sub, streamID, lay, frags)
	}
	for _, par := range d.fecTx.add(streamID, seq, frags, videoBytes, rsShare, now) {
		d.sendParity(subs, par, now)
	}
	d.markForwarded(streamID, now)
	return nil
}

// countLayers stamps a marked packet of a local stream with the counts of its layers (videolayer
// Mark.L0, L1), as this node numbers the units: the packetizer cannot know which of its packets
// become units. It returns the packet to seal, a copy when stamped, and its layer. The counts go
// up with the unit seq only while one goroutine sends a stream's units (the capture's pacer):
// BroadcastLocalVideo must not be called for one stream from two at once.
func (d *MediaDispatcher) countLayers(streamID string, seq uint32, pkt []byte) ([]byte, unitLayer) {
	m, off, ok := videolayer.Find(pkt)
	if !ok {
		return pkt, unitLayer{cap: capAll}
	}
	d.mu.Lock()
	if d.forgotten[streamID] {
		d.mu.Unlock()
		return pkt, unitLayer{cap: capAll} // the stream stopped while this frame was on its way
	}
	if d.layerCount == nil {
		d.layerCount = make(map[string]*[2]uint16)
	}
	c := d.layerCount[streamID]
	if c == nil {
		c = &[2]uint16{}
		d.layerCount[streamID] = c
	}
	class := m.Class()
	if m.Key {
		class = capBase
	}
	if class == capBase {
		c[0]++
	}
	if class <= capMid {
		c[1]++
	}
	m.L0, m.L1 = c[0], c[1]
	d.mu.Unlock()
	out := append([]byte(nil), pkt...)
	videolayer.SetCounts(out, off, m.L0, m.L1)
	return out, unitLayer{marked: true, mark: m, frame: seq - uint32(m.Index), cap: capAll}
}

// sendParity sends a parity of a local stream to the first hop of its tree.
func (d *MediaDispatcher) sendParity(subs []types.PeerID, par rsOut, now time.Time) {
	pkt := &MediaPacket{
		Kind:        FrameVideoRS,
		Seq:         par.first,
		Timestamp:   uint32(now.UnixMilli()),
		Broadcaster: d.selfID,
		StreamID:    par.streamID,
		FragIdx:     par.j,
		FragCount:   par.m,
		Payload:     par.payload,
	}
	raw := pkt.Encode()
	class := parityClass(pkt)
	sent := false
	for _, sub := range subs {
		if d.parityFor(sub, par.streamID, class) {
			d.outbox.SendVideo(sub, parityVideoClass(class), 0, transport.MediaVideo, raw)
			sent = true
		}
	}
	if sent {
		d.mu.Lock()
		if !d.forgotten[par.streamID] {
			d.streamLocked(par.streamID).ParitySent++
		}
		d.mu.Unlock()
	}
}

// parityVideoClass is the queue layer of a parity of the given class: it is cut with its frames.
func parityVideoClass(class uint8) VideoClass {
	switch class {
	case capBase:
		return VideoT0
	case capMid:
		return VideoT1
	}
	return VideoT2
}

// videoClass is the queue layer of a unit: keyframes, the base layer and what is not marked are T0.
func (u unitLayer) videoClass() VideoClass {
	if !u.marked || u.mark.Key {
		return VideoT0
	}
	switch u.mark.TID {
	case 0:
		return VideoT0
	case 1:
		return VideoT1
	}
	return VideoT2
}

// frameKey names a frame in an outbox queue (0: not a frame of a layered stream).
func frameKey(streamID string, u unitLayer) uint64 {
	if !u.marked {
		return 0
	}
	h := fnv.New32a()
	h.Write([]byte(streamID))
	return uint64(h.Sum32())<<32 | uint64(u.frame) + 1
}

// parityClass is the layer step a parity's block is left out at: its payload names the class.
func parityClass(p *MediaPacket) uint8 {
	if len(p.Payload) == 0 {
		return capBase
	}
	switch p.Payload[0] {
	case 1:
		return capMid
	case 2:
		return capAll
	}
	return capBase
}

// parityFor reports whether a parity of this class goes to a child: not when its cap leaves the
// class out, as the group would miss what it covers there.
func (d *MediaDispatcher) parityFor(child types.PeerID, streamID string, class uint8) bool {
	if class == capBase {
		return true
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	f := d.filters[linkKey{streamID, child}]
	return !f.active() || class <= f.cap
}

// flushParities sends the parities of groups a quiet stream left open.
func (d *MediaDispatcher) flushParities(now time.Time) {
	if d.streamEngine == nil || d.outbox == nil {
		return
	}
	for _, par := range d.fecTx.flush(rsShare, now) {
		if subs := d.streamEngine.GetDownstream(par.streamID, d.selfID); len(subs) > 0 {
			d.sendParity(subs, par, now)
		}
	}
}

// LocalVideoBytes is the video of this node's own streams it was given to send, bytes so far.
func (d *MediaDispatcher) LocalVideoBytes() uint64 { return d.localVideoBytes.Load() }

// BroadcastLocalStreamAudio sends a unit of a local stream's sound (a screen's audio) to the
// first hop of that stream's tree. It is not kept for retransmission: by the time a NACK comes
// back, the sound would be too late to play.
func (d *MediaDispatcher) BroadcastLocalStreamAudio(streamID string, opusBytes []byte) error {
	d.mu.Lock()
	if d.forgotten[streamID] {
		d.mu.Unlock()
		return nil // sound that was on its way when the stream stopped
	}
	ctr := d.streamAudioSeq[streamID]
	if ctr == nil {
		ctr = &atomic.Uint32{}
		d.streamAudioSeq[streamID] = ctr
	}
	d.mu.Unlock()

	frags, err := d.seal(FrameStreamAudio, streamID, ctr.Add(1), opusBytes, 0)
	if err != nil {
		return err
	}
	if d.streamEngine == nil {
		return nil
	}
	subs := d.streamEngine.GetDownstream(streamID, d.selfID)
	src, now := sourceKey{FrameStreamAudio, d.selfID, streamID}, time.Now()
	for _, sub := range subs {
		d.sendAudio(sub, src, transport.MediaVideo, frags, now)
	}
	if len(subs) > 0 {
		d.markForwarded(streamID, now)
	}
	return nil
}

func (d *MediaDispatcher) markForwarded(streamID string, now time.Time) {
	d.mu.Lock()
	if !d.forgotten[streamID] {
		d.lastForward[streamID] = now
	}
	d.mu.Unlock()
}

// FeederSilence reports how long the current feeder of a stream has been silent. A feeder that
// has not sent anything yet is measured from the first time we asked, which gives a new link
// the same grace period as an old one.
func (d *MediaDispatcher) FeederSilence(streamID string, feeder types.PeerID, now time.Time) time.Duration {
	k := linkKey{streamID, feeder}
	d.mu.Lock()
	defer d.mu.Unlock()
	if last, ok := d.lastFromFeeder[k]; ok {
		return now.Sub(last)
	}
	first, ok := d.watchSince[k]
	if !ok {
		d.watchSince[k] = now
		return 0
	}
	return now.Sub(first)
}

// sendPulses keeps every idle stream link alive so children can tell an idle stream from a
// dead feeder within a few hundred milliseconds.
func (d *MediaDispatcher) sendPulses(now time.Time) {
	if d.streamEngine == nil || d.outbox == nil {
		return
	}
	for streamID, children := range d.streamEngine.RelayDuties(d.selfID) {
		d.mu.Lock()
		// the duties were read before the lock: a stream may have stopped since
		idle := !d.forgotten[streamID] && now.Sub(d.lastForward[streamID]) >= PulseInterval
		if idle {
			d.lastForward[streamID] = now
		}
		d.mu.Unlock()
		if !idle {
			continue
		}
		pulse := (&MediaPacket{Kind: FramePulse, Broadcaster: d.selfID, StreamID: streamID, FragCount: 1}).Encode()
		for _, c := range children {
			d.outbox.Send(c, ClassAudio, transport.MediaVideo, pulse) // tiny: rides the audio lane
		}
	}
}

// seal encrypts a unit into wire fragments that leave reserve bytes of the datagram free.
func (d *MediaDispatcher) seal(kind FrameKind, streamID string, seq uint32, payload []byte, reserve int) ([][]byte, error) {
	d.mu.RLock()
	key := d.sendKeyLocked(time.Now())
	signKey := d.signKey
	d.mu.RUnlock()
	if key.key == nil {
		return nil, ErrBadKey // refuse to leak plaintext media
	}
	unit := &MediaPacket{
		Kind:        kind,
		Seq:         seq,
		Timestamp:   uint32(time.Now().UnixMilli()),
		Broadcaster: d.selfID,
		StreamID:    streamID,
		Payload:     payload,
	}
	if key.signers != nil && signKey != nil {
		unit.Payload = SignUnitPayload(unit, payload, signKey)
	}
	// the floor is read at every unit: it follows the paths the transport sends on now
	if floor := d.datagramFloor(); floor > 0 && floor < DatagramBudget {
		// the transport carries less than the v1 budget: leave the difference free in every
		// fragment, or a full one is refused with ErrDatagramTooLarge and the video is lost
		reserve += DatagramBudget - floor
	}
	return sealUnit(unit, key.key, reserve)
}

// Stats returns a snapshot of media counters.
func (d *MediaDispatcher) Stats() DispatcherStats {
	s := DispatcherStats{
		AudioDelivered:   d.audioDelivered.Load(),
		VideoDelivered:   d.videoDelivered.Load(),
		FragmentsRelayed: d.relayed.Load(),
		Duplicates:       d.duplicates.Load(),
		DecryptFailures:  d.decryptFailures.Load(),
		Forged:           d.forged.Load(),
		StageDropped:     d.stageDropped.Load(),
		SignerMismatch:   d.signerMismatch.Load(),
		Malformed:        d.malformed.Load(),
		IncompleteUnits:  d.incomplete.Load(),
		Retransmitted:    d.retransmitted.Load(),
		NackedUnits:      d.nacked.Load(),
		Recovered:        d.recovered.Load(),
	}
	if d.outbox != nil {
		s.Outbox = d.outbox.Stats()
	}
	return s
}

func (d *MediaDispatcher) housekeeping() {
	t := time.NewTicker(housekeepingTick)
	defer t.Stop()
	var lastGC time.Time
	for {
		select {
		case <-d.stop:
			return
		case now := <-t.C:
			d.sendPulses(now)
			d.flushParities(now)
			if now.Sub(lastGC) < time.Second {
				continue
			}
			lastGC = now
			if n := d.reasm.expire(now); n > 0 {
				d.incomplete.Add(uint64(n))
				// some fragments of these units never came, not even after NACKs
				d.lim.Log(d.log, slog.LevelWarn, "incomplete", "Dropped media units that never fully arrived",
					"units", n, "incomplete_total", d.incomplete.Load())
			}
			d.dedup.gc(now, 30*time.Second)
			d.repeat.gc(now)
			d.ring.expire(now)
			d.fecRx.gc(now)
			d.gcParity(now)
			d.mu.Lock()
			d.gcLayersLocked(now)
			for k, a := range d.nackAsked {
				if now.Sub(a.last) > time.Second {
					delete(d.nackAsked, k)
				}
			}
			for k, ts := range d.lastFromFeeder {
				if now.Sub(ts) > 30*time.Second {
					delete(d.lastFromFeeder, k)
				}
			}
			for k, ts := range d.watchSince {
				if now.Sub(ts) > 30*time.Second {
					delete(d.watchSince, k)
				}
			}
			for k, b := range d.resend {
				if now.Sub(b.at) > 10*time.Second {
					delete(d.resend, k) // refilled to the brim by now anyway
				}
			}
			d.mu.Unlock()
		}
	}
}

// OpenStream says a stream ID is in use (again): the room registered it. It ends what ForgetStream
// set up for that ID; nothing a late unit or frame does can end it.
func (d *MediaDispatcher) OpenStream(streamID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.unforgetLocked(streamID)
}

// StreamEnded reports whether the stream of this ID ended here and nothing that takes the ID back
// into use came since (OpenStream, a new watch).
func (d *MediaDispatcher) StreamEnded(streamID string) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.forgotten[streamID]
}

// markForgottenLocked remembers that a stream ended. A unit in flight lives for moments, so only the
// newest maxForgotten IDs are kept: other members name the IDs, and the list must not grow with what
// they send. An ID longer than a unit on the wire can name has none in flight. d.mu must be held.
func (d *MediaDispatcher) markForgottenLocked(streamID string) {
	if len(streamID) > MaxStreamIDLen || d.forgotten[streamID] {
		return
	}
	if len(d.forgottenOrder) >= maxForgotten {
		delete(d.forgotten, d.forgottenOrder[0])
		d.forgottenOrder = slices.Delete(d.forgottenOrder, 0, 1)
	}
	d.forgotten[streamID] = true
	d.forgottenOrder = append(d.forgottenOrder, streamID)
}

// unforgetLocked takes a stream ID back into use; d.mu must be held.
func (d *MediaDispatcher) unforgetLocked(streamID string) {
	if !d.forgotten[streamID] {
		return
	}
	delete(d.forgotten, streamID)
	i := slices.Index(d.forgottenOrder, streamID)
	d.forgottenOrder = slices.Delete(d.forgottenOrder, i, i+1)
}

// ForgetStream drops what this node kept of a stream that is over: its counters, sequence numbers
// and per-stream rate and layer state. A desktop starts a new stream for every share, so books kept
// after the stream ends would grow for as long as the call runs. Aggregate counters (what the
// transport and the outbox did) stay: they are not per stream. The ID is remembered as ended until
// OpenStream or a new watch takes it back, so what is still in flight for it writes nothing here.
func (d *MediaDispatcher) ForgetStream(streamID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.markForgottenLocked(streamID)
	delete(d.streamStats, streamID)
	delete(d.videoSeq, streamID)
	delete(d.parity, streamID)
	d.fecTx.forget(streamID)
	delete(d.streamAudioSeq, streamID)
	delete(d.lastForward, streamID)
	delete(d.rtt, streamID)
	delete(d.refWindows, streamID)
	delete(d.refBehind, streamID)
	delete(d.keyWanted, streamID)
	delete(d.feeders, streamID)
	delete(d.layerTop, streamID)
	delete(d.layerCount, streamID)
	delete(d.watchingStreams, streamID)
	delete(d.refStreams, streamID)
	for k := range d.lastDelivered {
		if k.streamID == streamID {
			delete(d.lastDelivered, k)
		}
	}
	for k := range d.missing {
		if k.streamID == streamID {
			delete(d.missing, k)
		}
	}
	for k := range d.lastFromFeeder {
		if k.streamID == streamID {
			delete(d.lastFromFeeder, k)
		}
	}
	for k := range d.watchSince {
		if k.streamID == streamID {
			delete(d.watchSince, k)
		}
	}
	for k := range d.nackAsked {
		if k.streamID == streamID {
			delete(d.nackAsked, k)
		}
	}
	for k := range d.filters {
		if k.streamID == streamID {
			delete(d.filters, k)
		}
	}
	for k := range d.caps {
		if k.streamID == streamID {
			delete(d.caps, k)
		}
	}
	for k := range d.renum {
		if k.streamID == streamID {
			delete(d.renum, k)
		}
	}
	for k := range d.lastLayer {
		if k.streamID == streamID {
			delete(d.lastLayer, k)
		}
	}
	d.dropGatesLocked(func(k sourceKey) bool { return k.streamID == streamID })
	d.rx.drop(streamID)
	d.arrival.drop(streamID)
}

// fromCall reports whether media relayed by from, from broadcaster, may be taken: both are in the
// call's voice tree (the coordinator, a member placed in it, a child we adopted, the parent we
// were moved to). A peer outside the call that knows its ID gets nothing in, and cannot fill the
// replay windows with forged sequence numbers. With no tree known yet, everything is taken.
func (d *MediaDispatcher) fromCall(from, broadcaster types.PeerID) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.voiceManifest == nil {
		return true
	}
	in := func(id types.PeerID) bool { return d.inCall[id] || id == d.upstreamOverride || d.adopted[id] }
	return in(from) && in(broadcaster)
}

// feederGrace is how long units of a stream are still taken from the feeder before the last tree
// change: the coordinator's update reaches the feeders and their children at slightly different
// times.
const feederGrace = 3 * time.Second

type feederState struct {
	cur, prev types.PeerID
	prevUntil time.Time
}

// fromFeeder reports whether a stream's units may be taken from this peer: the one the stream's
// tree feeds this node from (or fed it from a moment ago). Any other member could otherwise send a
// unit, sealed under the call's key, ahead of the real one, and on a relay that does not watch the
// stream, and so does not check signatures, it would take the real unit's place for the subtree.
// With no tree for the stream known here, everything from the call is taken.
func (d *MediaDispatcher) fromFeeder(streamID string, from types.PeerID, now time.Time) bool {
	if d.streamEngine == nil {
		return true
	}
	up, ok := d.streamEngine.GetUpstream(streamID, d.selfID)
	if !ok {
		return true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.forgotten[streamID] {
		return from == up // the tree was read before the stream stopped
	}
	if d.feeders == nil {
		d.feeders = make(map[string]feederState)
	}
	f := d.feeders[streamID]
	if f.cur != up {
		if f.cur != (types.PeerID{}) {
			f.prev, f.prevUntil = f.cur, now.Add(feederGrace)
			d.restartFiltersLocked(streamID)
		}
		f.cur = up
		d.feeders[streamID] = f
	}
	return from == up || (from == f.prev && now.Before(f.prevUntil))
}

// maxGivenUp bounds the units remembered as given up.
const maxGivenUp = 4096

// giveUpLocked remembers a unit given up; d.mu must be held.
func (d *MediaDispatcher) giveUpLocked(k ringKey) {
	if d.givenUp == nil || len(d.givenUp) >= maxGivenUp {
		d.givenUp = make(map[ringKey]struct{})
	}
	d.givenUp[k] = struct{}{}
}

// SetRefRecovery says whether a stream's broadcaster answers ref_invalidate.
func (d *MediaDispatcher) SetRefRecovery(streamID string, on bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !on {
		delete(d.refStreams, streamID)
		return
	}
	if d.refStreams == nil {
		d.refStreams = make(map[string]bool)
	}
	d.refStreams[streamID] = true
}

// SetRefWindow says how many of its newest frames a stream's encoder can leave out; 0: not known.
func (d *MediaDispatcher) SetRefWindow(streamID string, frames int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if frames <= 0 {
		delete(d.refWindows, streamID)
		return
	}
	if d.refWindows == nil {
		d.refWindows = make(map[string]int)
	}
	d.refWindows[streamID] = frames
}

// refWindowLocked is the window of a stream's encoder; d.mu must be held.
func (d *MediaDispatcher) refWindowLocked(streamID string) int {
	if n := d.refWindows[streamID]; n > 0 {
		return n
	}
	return refFrames
}

// SetRefBehindRelay says whether this node gets a stream through a relay, not from its broadcaster.
func (d *MediaDispatcher) SetRefBehindRelay(streamID string, behind bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !behind || d.forgotten[streamID] {
		delete(d.refBehind, streamID)
		return
	}
	if d.refBehind == nil {
		d.refBehind = make(map[string]bool)
	}
	d.refBehind[streamID] = true
}

// RefBehindRelay reports what SetRefBehindRelay was told of a stream.
func (d *MediaDispatcher) RefBehindRelay(streamID string) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.refBehind[streamID]
}

// RefRecovery reports what SetRefRecovery was told of a stream.
func (d *MediaDispatcher) RefRecovery(streamID string) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.refStreams[streamID]
}

// broadcasts says whether id may be the stream's broadcaster: the tree known here names it, or none is.
func (d *MediaDispatcher) broadcasts(streamID string, id types.PeerID) bool {
	if d.streamEngine == nil {
		return true
	}
	sm, ok := d.streamEngine.GetStreamManifest(streamID)
	return !ok || sm.Broadcaster == id
}

// noteRepaired counts a unit of a watched stream made whole with a fragment rebuilt from parity as one that did not
// come the first time, unless it was asked for again and so is counted already.
func (d *MediaDispatcher) noteRepaired(p *MediaPacket) {
	if p.Kind != FrameVideo {
		return
	}
	d.mu.RLock()
	_, asked := d.nackAsked[ringKey{p.StreamID, p.Seq}]
	watching := d.watchingStreams[p.StreamID]
	d.mu.RUnlock()
	if !asked && watching {
		d.rx.repaired(p.StreamID, 1)
	}
}
