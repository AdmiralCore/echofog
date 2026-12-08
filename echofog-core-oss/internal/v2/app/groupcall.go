package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// The calls of groups and of their voice rooms (T11.4). Who is in a call is not in the log: every
// member that takes part repeats a short announcement over chat/2 (an end-to-end message; the call's
// secret travels in it, as it did in v1), and a call nobody announced for callAliveFor is over. The
// announcement is a text message whose metadata starts with callPrefix; the app takes it before it is
// shown as a message (OnIncoming).

const (
	callPrefix    = "fogcall2:"
	maxCallWire   = 1 << 10
	maxCallID     = 128
	maxGroupCalls = 512
	maxInCall     = 256
	// callAliveEvery is how often a member in a call repeats the announcement; callAliveFor is how long a
	// call lasts without one.
	callAliveEvery = 45 * time.Second
	callAliveFor   = 150 * time.Second
)

// GroupCallInfo is a call going on in a group.
type GroupCallInfo struct {
	Room        string // the voice room ("" the group's own call)
	CallID      string
	Coordinator string // the call layer's peer that coordinates the media (a device ID on v2)
	From        string // hex node ID of who started it
	Members     []string
	StartedAt   int64
	LastSeen    int64
}

type callWire struct {
	V int    `json:"v"`
	K string `json:"k"` // call, alive, end, leave
	G string `json:"g"`
	R string `json:"r,omitempty"`
	C string `json:"c"`
	O string `json:"o,omitempty"` // the account that owns the call
	// D is the call layer's peer that coordinates the media. On v2 that is a device ID, while O is
	// the account; a v1 client sends no D and gets the call of its own call layer, whose peer is
	// the account.
	D string `json:"d,omitempty"`
	// F is the hex node ID of who started the call. The sender of a "call" is its starter; a member
	// that missed the start learns it from a keep-alive, and it must not be taken for the starter.
	F string `json:"f,omitempty"`
	// Th and P are a throw at the speaker in a room (MSG-FUN-7): the projectile and the peer ID of
	// the avatar it flies at. X is the room's setting: whether throws are allowed. All optional; a
	// client that does not know them ignores the message.
	Th string `json:"t,omitempty"`
	P  string `json:"p,omitempty"`
	X  *bool  `json:"x,omitempty"`
	// S are the room's switches (CALL-EVENTS-1): name -> boolean, set by a moderator with "rcfg" and
	// repeated in a moderator's "call" and "alive" so that a member who comes late learns them. E is
	// the payload of an event type that has more than t and p. Both optional; a client that does not
	// know them ignores them.
	S map[string]json.RawMessage `json:"s,omitempty"`
	E json.RawMessage            `json:"e,omitempty"`
	// The door of a voice room (MSG-KNOCK-1b, services.md 9.4): DV marks a call with a door, SL is its salt,
	// KP and CH belong to a knock (the knocker's device and the coordinator's challenge), TK to an admit (the
	// opener's signed ticket). All optional; a client that does not know them ignores them.
	DV int    `json:"dv,omitempty"`
	SL string `json:"sl,omitempty"`
	KP string `json:"kp,omitempty"`
	CH string `json:"ch,omitempty"`
	TK string `json:"tk,omitempty"`
	// WV and WK are the whisper of a voice room (MSG-VWHISPER-1, vwhisper.md §4): the version of whisper the
	// member can receive and its per-call whisper key (base64url, 43 characters). Both optional; a client
	// that does not know them ignores them.
	WV int    `json:"wv,omitempty"`
	WK string `json:"wk,omitempty"`
	// SK is the member's own unit signing key for this call (CALL-SIGN-1, call-events.md): 32 bytes, base64url, 43
	// characters. A receiver keeps it as the key that member signs with, whatever a coordinator says. Optional; a
	// client that does not know it ignores it.
	SK string `json:"sk,omitempty"`
	// SV, SN, SM and SR are the stage of a voice room (MSG-STAGE-1, stage.md §10): the node can judge and obey a stage; the epoch and the
	// roster hash it holds; the mode a host announces (a pointer: 0 is a value). All optional; a client that does not know them ignores them.
	SV int    `json:"sv,omitempty"`
	SN uint32 `json:"sn,omitempty"`
	SM *int   `json:"sm,omitempty"`
	SR string `json:"sr,omitempty"`
	// AG is how many seconds the room has existed by the count of whoever announces it: a duration, so
	// clocks do not matter. An announcement without it is one of the old kind and takes no part in the
	// merging of two rooms of one channel. LV says the room is live. Both go in "call" and "alive".
	AG *uint32 `json:"ag,omitempty"`
	LV bool    `json:"lv,omitempty"`
	// NM is how many are in the room by the count of the announcer, NC a nonce of 8 bytes (base64url) that makes
	// every announcement one of its own: a second copy is dropped. Neither is signed apart, as AG and LV.
	NM int    `json:"nm,omitempty"`
	NC string `json:"nc,omitempty"`
}

// maxRoomAge bounds the age a call announcement may claim, in seconds.
const maxRoomAge = 86400

type gcall struct {
	GroupCallInfo
	owner     string                // the account that owns the call (the wire's O)
	door      doorCall              // the door of the call, if it has one (groupdoor.go)
	in        map[string]int64      // hex node ID -> when it last announced
	whisper   map[string]whisperKey // hex node ID -> the whisper key it announced (whisper.go)
	sign      map[string]signKey    // hex node ID -> the unit signing key it announced (signkeys.go)
	heardMod  bool                  // a moderator has announced the room's state since this node knew the call
	stage     *stageCall            // the stage of the call (stage.go)
	aliveSent time.Time
	// born is when a live room began by the count of this node (zero: not a live room); beaconHeard is when
	// another last announced it as live (roommerge.go).
	born        time.Time
	beaconHeard time.Time
	// mailed is when this node last wrote the live room into queues; byLetter, that it was told of by letter.
	mailed   time.Time
	byLetter bool
}

// callBook is what this node knows of the calls of its groups.
type callBook struct {
	mu    sync.Mutex
	m     map[string]*gcall
	last  map[string]time.Time // hex node ID -> when it last started a call here
	ended map[string]endedCall // a kept "this call is over" for the announcements still on their way
	// sw are the room switches (CALL-EVENTS-1): sw[key][name] says whether a room allows a type of
	// event (absent: yes); limit is the receiver's rate counters of the events of the registry.
	sw    map[string]map[string]bool
	limit *eventLimiter
	// dice are the engines of the rolls of each room (MSG-DICE-1); stashEvs and stashPost carry what a stateful type
	// produced from the receive path to its tail; diceOptOut: the person only watches; diceAfter makes a timer.
	dice       map[string]*diceRoom
	stashEvs   []GroupEvent
	stashPost  []func()
	diceOptOut bool
	diceAfter  func(d time.Duration, f func()) *time.Timer
	rooms      roomBook // what is remembered of voice rooms (roommerge.go)
}

// endedCall remembers a call of a room or a group that was closed, so a keep-alive that crossed the
// end on the wire does not put it back. A new call has a new id and is not held back.
type endedCall struct {
	id string
	at time.Time
}

const maxCallSenders = 4096

// ownsCall says whether the sender may change the call that is going on or end it: who started it, the
// account named when it was first announced, or a member who may moderate the group.
func (a *App) ownsCall(g *gcall, fromHex string, peer types.PeerID, moderator bool) bool {
	return moderator || fromHex == g.From || g.owner == peer.String()
}

// mayEndCall says whether the sender may close the call. A room's call belongs to the room, not to
// whoever started it: the last one out may always close it, or a room abandoned by a non-starter
// would stay in the list until it lapses. A group's ringing call stays with who owns it.
func (a *App) mayEndCall(g *gcall, fromHex string, peer types.PeerID, moderator bool) bool {
	return g.Room != "" || a.ownsCall(g, fromHex, peer, moderator)
}

// callPeer is this node's peer in the call layer: the device ID on v2. A build without one names the
// account, as v1 does.
func (a *App) callPeer() types.PeerID {
	if a.cfg.CallPeer != (types.PeerID{}) {
		return a.cfg.CallPeer
	}
	return a.cfg.Self
}

// admit says whether a new call announced by sender may be shown now: not sooner than the cooldown after
// the sender's last one, and not beyond the cap of calls going on in the group. A refusal is silence.
// Call with mu held; the clock is the injected one.
func (b *callBook) admit(a *App, group, key, sender string, now time.Time) bool {
	cool := a.cfg.CallCooldown
	if cool == 0 {
		cool = 30 * time.Second
	}
	if cool > 0 {
		if t, ok := b.last[sender]; ok && now.Sub(t) < cool && !now.Before(t) {
			return false
		}
	}
	max := a.cfg.MaxGroupCalls
	if max <= 0 {
		max = 16
	}
	n := 0
	for k := range b.m {
		if k != key && strings.HasPrefix(k, callKey(group, "")) && b.live(k, now) != nil {
			n++
		}
	}
	if n >= max {
		return false
	}
	if b.last == nil || len(b.last) >= maxCallSenders {
		b.last = map[string]time.Time{}
	}
	b.last[sender] = now
	return true
}

func callKey(group, room string) string { return group + "\x00" + room }

func (a *App) nowT() time.Time { return a.cfg.Clock.Now() }

// callEnv checks that this node may call in the group (and its room) and returns the group's log.
func (a *App) callEnv(group, room string) (Convs, convlog.Conv, error) {
	_, cv, c, _, err := a.grp(group)
	if err != nil {
		return nil, convlog.Conv{}, err
	}
	l := cv.Log()
	if !l.Participant(c, l.Self()) {
		return nil, convlog.Conv{}, ErrNoGroup
	}
	if room != "" {
		ch, ok := l.ChannelOf(c, room)
		if !ok || ch.Removed || !ch.Voice {
			return nil, convlog.Conv{}, ErrBadGroup
		}
	}
	if !l.RightsIn(c, l.Self(), room).Voice {
		return nil, convlog.Conv{}, ErrNoRight
	}
	return cv, c, nil
}

func (a *App) selfNodeHex() string { return hex.EncodeToString(a.cfg.Self[:]) }

// others lists the nodes of the group's members but this one.
func (a *App) others(c convlog.Conv) [][32]byte {
	if a.cfg.Groups == nil {
		return nil
	}
	var out [][32]byte
	for _, pub := range a.cfg.Groups.Members(c) {
		if n := convsync.NodeOf(pub); n != a.cfg.Self {
			out = append(out, n)
		}
	}
	return out
}

func (a *App) callSend(ctx context.Context, to [][32]byte, w callWire) {
	if a.cfg.Chat == nil || len(to) == 0 {
		return
	}
	raw, err := json.Marshal(w)
	if err != nil {
		return
	}
	pm := &chatpb.PersonalMessageProto{Metadata: callPrefix + string(raw)}
	for _, n := range a.routeRoom(ctx, to, w, pm) {
		_, err := a.cfg.Chat.Send(ctx, n, pm)
		if w.K == "call" || w.K == "end" || err != nil {
			dlCall("call send", w.G, w.R, w.C, "kind", w.K, "to", chat.ShortID(n[:]), "result", chat.ErrorClass(err))
		}
	}
}

// live returns a call that has not lapsed; a lapsed one is forgotten. Call with mu held.
func (b *callBook) live(key string, now time.Time) *gcall {
	g, ok := b.m[key]
	if !ok {
		return nil
	}
	if now.Sub(time.Unix(g.LastSeen, 0)) > g.lapse() {
		delete(b.m, key)
		group, room, _ := strings.Cut(key, "\x00")
		dlCall("call expired", group, room, g.CallID)
		return nil
	}
	return g
}

// markEnded remembers that the call in key is over: an announcement of the same id still crossing
// the wire is silence. The book is bounded: when it is full, the lapsed go first and then the oldest,
// never the whole book at once, or a room closed a moment ago would come back on a late "alive".
// Call with mu held.
func (b *callBook) markEnded(key, id string, now time.Time) {
	if b.ended == nil {
		b.ended = map[string]endedCall{}
	}
	if _, ok := b.ended[key]; !ok && len(b.ended) >= maxGroupCalls {
		var oldest string
		var oldestAt time.Time
		for k, e := range b.ended {
			if now.Sub(e.at) > callAliveFor {
				delete(b.ended, k) // lapsed: it holds nothing back anyway
				continue
			}
			if oldest == "" || e.at.Before(oldestAt) {
				oldest, oldestAt = k, e.at
			}
		}
		if len(b.ended) >= maxGroupCalls && oldest != "" {
			delete(b.ended, oldest)
		}
	}
	b.ended[key] = endedCall{id: id, at: now}
}

// justEnded says whether id is a call of key that was closed lately. Call with mu held.
func (b *callBook) justEnded(key, id string, now time.Time) bool {
	e, ok := b.ended[key]
	if !ok {
		return false
	}
	if now.Sub(e.at) > callAliveFor {
		delete(b.ended, key)
		return false
	}
	return e.id == id
}

func (b *callBook) put(key string, g *gcall, now time.Time) bool {
	if b.m == nil {
		b.m = map[string]*gcall{}
	}
	if _, ok := b.m[key]; !ok && len(b.m) >= maxGroupCalls {
		for k, old := range b.m { // the lapsed go first
			if now.Sub(time.Unix(old.LastSeen, 0)) > old.lapse() {
				delete(b.m, k)
			}
		}
		if len(b.m) >= maxGroupCalls {
			return false
		}
	}
	b.m[key] = g
	return true
}

func (g *gcall) snapshot() GroupCallInfo {
	out := g.GroupCallInfo
	out.Members = make([]string, 0, len(g.in))
	for n := range g.in {
		out.Members = append(out.Members, n)
	}
	sort.Strings(out.Members)
	return out
}

// StartGroupCall starts the call of a group, or returns the one going on.
func (a *App) StartGroupCall(ctx context.Context, group string) (GroupCallInfo, error) {
	return a.startCall(ctx, group, "")
}

// StartRoomCall starts the call of a voice room, or returns the one going on. A room's call never rings.
func (a *App) StartRoomCall(ctx context.Context, group, room string) (GroupCallInfo, error) {
	if room == "" {
		return GroupCallInfo{}, ErrBadGroup
	}
	return a.startCall(ctx, group, room)
}

func (a *App) startCall(ctx context.Context, group, room string) (GroupCallInfo, error) {
	cv, c, err := a.callEnv(group, room)
	if err != nil {
		return GroupCallInfo{}, err
	}
	key := callKey(group, room)
	self := a.selfNodeHex()
	if room != "" {
		a.gc.mu.Lock()
		g := a.gc.live(key, a.nowT())
		if g != nil && g.silent(self, a.nowT(), roomSilent) {
			delete(a.gc.m, key)
			g = nil
		}
		a.gc.mu.Unlock()
		if g == nil {
			a.askRoom(ctx, c, group, room)
		}
	}
	now := a.nowT()
	a.gc.mu.Lock()
	if g := a.gc.live(key, now); g != nil {
		out := g.snapshot()
		a.gc.mu.Unlock()
		dlCall("room found", group, room, out.CallID)
		return out, nil
	}
	owner := cv.Log().Self().String() // the account that owns the call
	media := a.callPeer().String()    // the call layer's peer that coordinates it
	g := &gcall{GroupCallInfo: GroupCallInfo{Room: room, CallID: call.NewInviteSecret(), Coordinator: media, From: self,
		StartedAt: now.Unix(), LastSeen: now.Unix()}, owner: owner, in: map[string]int64{self: now.Unix()}, aliveSent: now}
	if !a.gc.put(key, g, now) {
		a.gc.mu.Unlock()
		return GroupCallInfo{}, ErrTooManyTransfers
	}
	g.stg().confirmed = true // this node started the call: the starter is itself
	g.stg().st.Enter(now)
	if room != "" {
		g.born, g.mailed = now, now
	}
	first := callWire{V: 1, K: "call", G: group, R: room, C: g.CallID, O: owner, D: media, F: self}
	g.liveMark(&first, now)
	out := g.snapshot()
	sn, sm, sr := a.stageAnnounce(g, key)
	a.gc.mu.Unlock()
	if room != "" {
		a.armBeacons()
	}
	sv := a.stageSV(out.CallID)
	wv, wk := a.whisperAnnounce(out.CallID)
	first.WV, first.WK, first.SK = wv, wk, a.signAnnounce(out.CallID)
	first.SV, first.SN, first.SM, first.SR = sv, sn, sm, sr
	dlCall("room created", group, room, out.CallID)
	a.callSend(ctx, a.others(c), first)
	return out, nil
}

// ActiveGroupCall is the call going on in a group or one of its rooms.
func (a *App) ActiveGroupCall(group, room string) (GroupCallInfo, bool) {
	a.gc.mu.Lock()
	defer a.gc.mu.Unlock()
	now := a.nowT()
	g := a.gc.live(callKey(group, room), now)
	if g == nil {
		return GroupCallInfo{}, false
	}
	// the count is the list's: a member who has not announced itself for as long as a call lives
	// unannounced is not counted, though its "leave" may never come
	out := g.GroupCallInfo
	out.Members = make([]string, 0, len(g.in))
	for n, at := range g.in {
		if now.Sub(time.Unix(at, 0)) <= callAliveFor {
			out.Members = append(out.Members, n)
		}
	}
	sort.Strings(out.Members)
	return out, true
}

// KeepGroupCallAlive tells the others that the call goes on and that this node is in it. The UI calls
// it every callAliveEvery while the user is in the call; announcements closer together are skipped.
func (a *App) KeepGroupCallAlive(ctx context.Context, group, room, callID, coordinator string) error {
	if callID == "" || coordinator == "" || len(callID) > maxCallID || len(coordinator) > maxCallID {
		return ErrBadGroup
	}
	cv, c, err := a.callEnv(group, room)
	if err != nil {
		return err
	}
	defer a.stageSync(callID) // a node that has just come into a call that is in stage takes the judge and the gate now
	now := a.nowT()
	key := callKey(group, room)
	self := a.selfNodeHex()
	a.gc.mu.Lock()
	g := a.gc.live(key, now)
	if g == nil || g.CallID != callID {
		// A keep-alive refreshes a call this node knows; it never makes one. A call it does not know
		// (the late keep of a closed room, or the first word of a call whose start it missed) stays
		// unknown: the tombstone of the end is silence, and the starter and the owner travel in the
		// signed announcement of the start, never in a local timer.
		a.gc.mu.Unlock()
		return nil
	}
	g.LastSeen = now.Unix()
	if _, was := g.in[self]; !was {
		if g.mailed.IsZero() {
			g.mailed = now
		}
		g.stg().st.Enter(now) // this node enters the call: the hold of a late entry starts (stage.md §4.3)
	}
	g.in[self] = now.Unix()
	if !g.aliveSent.IsZero() && now.Sub(g.aliveSent) >= 0 && now.Sub(g.aliveSent) < callAliveEvery/2 {
		a.gc.mu.Unlock()
		return nil
	}
	g.aliveSent = now
	wire, finish := a.aliveLocked(cv, c, g, key, group, room, coordinator)
	a.gc.mu.Unlock()
	if room != "" {
		a.armBeacons()
	}
	finish(&wire)
	a.callSend(ctx, a.others(c), wire)
	return nil
}

// aliveLocked is the keep-alive of a call this node is in; finish adds, outside the lock, what is asked of the
// call layer. Call with gc.mu held.
func (a *App) aliveLocked(cv Convs, c convlog.Conv, g *gcall, key, group, room, coordinator string) (callWire, func(*callWire)) {
	self, callID := a.selfNodeHex(), g.CallID
	// the call keeps the starter and the owner it got from the signed start: this sender's own
	// account is neither, and a member that missed the start must not pin the call on this node.
	owner, from := g.owner, g.From
	dsl := ""
	if g.door.on {
		dsl = g.door.salt
	}
	if owner == "" {
		owner = cv.Log().Self().String()
	}
	if from == "" {
		from = self
	}
	var sw map[string]json.RawMessage
	if room != "" && cv.Log().RightsIn(c, cv.Log().Self(), room).Moderate {
		sw = switchesWire(a.gc.switchesOf(key)) // a member who comes late learns the switches from a moderator
	}
	sn, sm, sr := a.stageAnnounce(g, key)
	wire := callWire{V: 1, K: "alive", G: group, R: room, C: callID, O: owner, D: coordinator, F: from, S: sw, SN: sn, SM: sm, SR: sr}
	if dsl != "" { // a call with a door repeats its salt and version in every keep-alive (services.md 9.4.4)
		wire.DV, wire.SL = 1, dsl
	}
	g.liveMark(&wire, a.nowT())
	return wire, func(w *callWire) {
		w.SV = a.stageSV(callID)
		w.WV, w.WK = a.whisperAnnounce(callID)
		w.SK = a.signAnnounce(callID)
	}
}

// EndGroupCall ends the call of a group or a room for everybody.
func (a *App) EndGroupCall(ctx context.Context, group, room, callID string) error {
	_, c, err := a.callEnv(group, room)
	if err != nil {
		return err
	}
	key := callKey(group, room)
	a.gc.mu.Lock()
	g := a.gc.live(key, a.nowT())
	if g == nil || callID != "" && g.CallID != callID {
		a.gc.mu.Unlock()
		return ErrNoCall
	}
	id := g.CallID
	delete(a.gc.m, key)
	a.gc.markEnded(key, id, a.nowT())
	a.gc.mu.Unlock()
	a.stageGone(id)
	dlCall("call ended here", group, room, id)
	a.callSend(ctx, a.others(c), callWire{V: 1, K: "end", G: group, R: room, C: id})
	return nil
}

// LeaveRoomCall says this node left a room whose call goes on: it is no longer among who is in it.
func (a *App) LeaveRoomCall(ctx context.Context, group, room, callID string) error {
	if room == "" {
		return ErrBadGroup
	}
	_, c, err := a.callEnv(group, room)
	if err != nil {
		return err
	}
	a.gc.mu.Lock()
	if g := a.gc.live(callKey(group, room), a.nowT()); g != nil && g.CallID == callID {
		delete(g.in, a.selfNodeHex())
		if g.stage != nil {
			g.stage.gateOn, g.stage.muted, g.stage.holdOn = false, false, false
		}
	}
	a.gc.mu.Unlock()
	a.stageGone(callID)
	a.callSend(ctx, a.others(c), callWire{V: 1, K: "leave", G: group, R: room, C: callID})
	return nil
}

// ForgetGroupCalls drops what is known of the calls of the groups.
func (a *App) ForgetGroupCalls() {
	a.gc.mu.Lock()
	var ids []string
	for _, g := range a.gc.m {
		if g != nil && g.stage != nil && g.stage.gateOn {
			ids = append(ids, g.CallID)
		}
	}
	a.gc.m = nil
	a.gc.ended = nil
	a.gc.sw = nil
	a.gc.limit = nil
	a.gc.rooms.stop()
	a.gc.mu.Unlock()
	for _, id := range ids {
		a.stageGone(id)
	}
}

// EndCalls leaves the calls of groups and rooms this node is in when the node stops, as the call
// layer's own exit does: calls this node started are ended for everybody, the others get a leave
// (CALLS-STOP-1). A node that stops is not a member that left quietly.
func (a *App) EndCalls(ctx context.Context) (told [][32]byte) {
	self := a.selfNodeHex()
	now := a.nowT()
	type callExit struct {
		group, room, id string
		end             bool
	}
	var exits []callExit
	var gone []string
	a.gc.mu.Lock()
	for key, g := range a.gc.m {
		if g == nil || g.CallID == "" {
			continue
		}
		if _, in := g.in[self]; !in {
			continue
		}
		if a.gc.live(key, now) == nil {
			continue
		}
		group, room, ok := strings.Cut(key, "\x00")
		if !ok {
			continue
		}
		exit := callExit{group: group, room: room, id: g.CallID, end: g.From == self}
		a.stageGoneLater(&gone, g)
		if exit.end {
			delete(a.gc.m, key)
			a.gc.markEnded(key, g.CallID, now)
		} else {
			delete(g.in, self)
		}
		exits = append(exits, exit)
	}
	a.gc.mu.Unlock()
	for _, id := range gone {
		a.stageGone(id)
	}
	for _, exit := range exits {
		// The members are found in the group's log; a stopped node does not insist on a group it
		// cannot open any more.
		_, c, err := a.callEnv(exit.group, exit.room)
		if err != nil {
			continue
		}
		kind := "leave"
		if exit.end {
			kind = "end"
		}
		to := a.others(c)
		a.callSend(ctx, to, callWire{V: 1, K: kind, G: exit.group, R: exit.room, C: exit.id})
		told = append(told, to...)
	}
	return told
}

func (a *App) isCallWire(pm *chatpb.PersonalMessageProto) bool {
	return strings.HasPrefix(pm.GetMetadata(), callPrefix)
}

// OnGroupCall takes an announcement of a call from an authenticated account. It reports whether the
// message was one, so that it is not shown as a chat message; every refusal is silence: a sender that
// is no member (removed, banned, a stranger), a right it does not have, a group or a room that is not
// there, a call id that is none.
func (a *App) OnGroupCall(ctx context.Context, from [32]byte, pm *chatpb.PersonalMessageProto) bool {
	md := pm.GetMetadata()
	if !strings.HasPrefix(md, callPrefix) {
		return false
	}
	if len(md) > maxCallWire || a.cfg.Groups == nil || a.cfg.Convs == nil || a.cfg.PubOf == nil {
		return true
	}
	w, et, ok := parseCallWire(a.registry(), md)
	if !ok {
		return true
	}
	if _, ok := a.cfg.Groups.rec(w.G); !ok {
		return true
	}
	pub, byLetter := letterOf(ctx)
	if !byLetter {
		var err error
		if pub, err = a.cfg.PubOf(ctx, from); err != nil {
			return true
		}
	}
	if convsync.NodeOf(pub) != from {
		return true
	}
	c := convlog.Group(w.G)
	l := a.cfg.Convs.Log()
	peer := types.PeerPubKeyToID(types.PeerPublicKey(pub))
	if l.Open(c) != nil || !l.Participant(c, l.Self()) || !l.Participant(c, peer) {
		return true
	}
	if w.R != "" {
		ch, ok := l.ChannelOf(c, w.R)
		if !ok || ch.Removed || !ch.Voice {
			return true
		}
	}
	if !l.RightsIn(c, peer, w.R).Voice {
		return true
	}
	if a.blockedNode(from) {
		return true // a blocked contact does not ring, whatever group it speaks in
	}
	now := a.nowT()
	if w.R != "" && (w.K == "call" || w.K == "alive" || w.K == "enter") {
		if at, ok := roomStored(ctx); ok && now.Sub(at) > roomStale {
			return true // it lay too long: whatever it says of the room is over
		}
	}
	key := callKey(w.G, w.R)
	fromHex := hex.EncodeToString(from[:])
	// Who started the call: the sender of a "call", or the starter a keep-alive carries (only a
	// member can be named). A node that missed the start takes its record from this, so that the
	// starter's "end" is not refused here.
	started := fromHex
	if w.K == "alive" && w.F != "" && (w.F == fromHex || a.memberNode(c, w.F)) {
		started = w.F
	}
	var evs []GroupEvent
	var post []func()            // what runs after the lock is released (the door hands a ticket to the call layer)
	var announce map[string]bool // the switches to tell a member who has just announced itself
	a.gc.mu.Lock()
	g := a.gc.live(key, now)
	switch w.K {
	case "call", "alive":
		if w.O == "" || !coordinatorIn(l, c, w.O) {
			a.gc.mu.Unlock()
			return true
		}
		media := w.D
		if media == "" {
			media = w.O // a v1 client: its call layer names the account
		}
		fresh := g == nil || g.CallID != w.C
		if (fresh || g.door.on) && !a.doorAnnouncementOK(c, &w, fromHex) {
			a.gc.mu.Unlock()
			return true // a door id that does not commit to its starter, or one that disagrees with its record
		}
		if w.R != "" && w.NC != "" && a.gc.rooms.replayed(w.C, w.NC, now) {
			a.gc.mu.Unlock()
			return true
		}
		live := w.R != "" && w.AG != nil && w.DV == 0
		if fresh {
			if a.gc.justEnded(key, w.C, now) {
				a.gc.mu.Unlock()
				return true // an announcement that crossed the end of this call on the wire
			}
			if g != nil {
				dlCall("room announced: another call of the same channel", w.G, w.R, w.C, "known", dlCallID(g.CallID), "from", chat.ShortID(from[:]))
			}
			merged := false
			if g != nil && live && !g.born.IsZero() {
				// two live rooms of one channel: the table of merging decides, whoever the announcer is
				replace, mev, mpost := a.otherRoom(g, key, &w, fromHex, byLetter, now)
				if !replace {
					a.gc.mu.Unlock()
					for _, ev := range mev {
						a.emitGroup(ev)
					}
					return true
				}
				merged = true
				evs, post = append(evs, mev...), append(post, mpost...)
			} else if g != nil && !a.ownsCall(g, fromHex, peer, l.RightsIn(c, peer, w.R).Moderate) ||
				!(g == nil && a.gc.rooms.asked(key)) && !a.gc.admit(a, w.G, key, fromHex, now) { // an answer we wait for is not spaced out
				// a call that is going on changes hands only with who owns it; a new one is spaced out and capped
				a.gc.mu.Unlock()
				return true
			}
			g = &gcall{GroupCallInfo: GroupCallInfo{Room: w.R, CallID: w.C, Coordinator: media, From: started, StartedAt: now.Unix()},
				owner: w.O, in: map[string]int64{}}
			g.door = a.doorOf(&w, started)
			a.confirmStarter(g, &w, fromHex) // only here, when the record is made (U1)
			if live {
				g.born = now.Add(-time.Duration(*w.AG) * time.Second)
				if byLetter && !merged {
					a.gc.rooms.credible(key+"\x00"+w.C, *w.AG, now)
				}
			}
			if !a.gc.put(key, g, now) {
				a.gc.mu.Unlock()
				return true
			}
			if w.R != "" {
				a.gc.rooms.found(key)
			}
			kind := "callactive" // a call that is under way, or a room's: never rings
			if w.K == "call" && w.R == "" {
				kind = "call"
			}
			dlCall("room announced", w.G, w.R, w.C, "from", chat.ShortID(from[:]), "rings", kind == "call")
			evs = append(evs, GroupEvent{Kind: kind, Group: w.G, From: started, CallID: w.C, Coordinator: media, Room: w.R})
		} else if live && byLetter && !g.born.IsZero() && a.gc.rooms.credible(key+"\x00"+w.C, *w.AG, now) {
			if born := now.Add(-time.Duration(*w.AG) * time.Second); born.Before(g.born) {
				g.born = born // the room is as old as the oldest count of those in it
			}
		}
		if w.LV {
			g.beaconHeard = now
		}
		g.byLetter = g.byLetter || byLetter
		g.LastSeen = now.Unix()
		a.doorNoteAlive(g, &w, now)
		a.noteWhisper(g, &w, fromHex, pm.GetTimestamp(), l.RightsIn(c, peer, w.R).Moderate)
		if changed := a.noteSign(g, &w, fromHex, pm.GetTimestamp()); changed || w.SK != "" {
			// the call layer checks its signers again, outside the lock: a key changed, or the account behind a call peer
			// became known since the last announcement (every announcement is one chance to resolve a member)
			callID := g.CallID
			post = append(post, func() { a.signChanged(callID) })
		}
		isNew := g.in[fromHex] == 0
		if len(g.in) < maxInCall || g.in[fromHex] != 0 {
			g.in[fromHex] = now.Unix()
		}
		post = append(post, a.noteStageMembers(g, key, &w, fromHex, isNew, now)...)
		if g.stage != nil {
			a.stageRefresh(g, key)
		}
		// the switches of a room come from a moderator's announcement (call-events.md §5.1); an event for
		// the screen only when one changed, so that a repeated announcement is not a stream of them
		if w.R != "" && len(w.S) > 0 && l.RightsIn(c, peer, w.R).Moderate {
			if applied, changed := a.gc.applySwitches(a.registry(), key, w.S); changed {
				evs = append(evs, cfgEvent(w.G, w.R, w.C, applied))
				if on, set := applied["stage"]; set && !on {
					sev, spost := a.stageSwitchedOff(g, key)
					evs, post = append(evs, sev...), append(post, spost...)
				}
			}
		}
		// and a moderator's node tells a member who has just come in what the room's switches are
		if w.R != "" && isNew && fromHex != a.selfNodeHex() && l.RightsIn(c, l.Self(), w.R).Moderate {
			announce = a.gc.switchesOf(key)
		}
	case "enter":
		if a.answerEnter(g, key, fromHex, now) {
			id := g.CallID
			post = append(post, func() { a.roomAnswer(ctx, w.G, w.R, id, from) })
		}
	case "leave":
		if g != nil && g.CallID == w.C {
			delete(g.in, fromHex)
			if g.stage != nil {
				g.stage.hands.Lower(fromHex)
				a.stageRefresh(g, key)
			}
			a.forgetSign(g, fromHex)
			dev, dpost := a.diceGone(key, fromHex, g, now)
			evs = append(evs, dev...)
			post = append(post, dpost...)
		}
	case "end":
		if g != nil && g.CallID == w.C && a.mayEndCall(g, fromHex, peer, l.RightsIn(c, peer, w.R).Moderate) {
			delete(a.gc.m, key)
			if g.stage != nil && g.stage.gateOn {
				endedID := g.CallID
				post = append(post, func() { a.stageGone(endedID) })
			}
			if dr := a.gc.dice[key]; dr != nil {
				dr.stop()
				delete(a.gc.dice, key)
			}
			a.gc.markEnded(key, w.C, now)
			dlCall("call ended by announcement", w.G, w.R, w.C, "from", chat.ShortID(from[:]))
			delete(a.gc.last, g.From) // who started it may start the next one at once
			delete(a.gc.last, fromHex)
			evs = append(evs, GroupEvent{Kind: "callend", Group: w.G, From: fromHex, CallID: w.C, Room: w.R})
		}
	case "knock", "knockcancel", "admit":
		dev, dpost := a.onDoorKindLocked(&w, from, fromHex, peer, l, c, g, now)
		evs = append(evs, dev...)
		post = append(post, dpost...)
	case "tcfg", "rcfg":
		// the room's switches: only a moderator of the room may change them, and only while its call is
		// going on. A name the registry does not know is ignored.
		if w.R == "" || g == nil || g.CallID != w.C || !l.RightsIn(c, peer, w.R).Moderate {
			break
		}
		in := w.S
		if w.K == "tcfg" { // the first version's setting of the throw
			if w.X == nil {
				break
			}
			in = switchesWire(map[string]bool{"throw": *w.X})
		}
		g.heardMod = true // a moderator has told the room's state (vwhisper.md §10)
		if applied, _ := a.gc.applySwitches(a.registry(), key, in); len(applied) > 0 {
			evs = append(evs, cfgEvent(w.G, w.R, w.C, applied))
			if on, set := applied["stage"]; set && !on {
				sev, spost := a.stageSwitchedOff(g, key)
				evs, post = append(evs, sev...), append(post, spost...)
			}
		}
	default:
		// an event of the registry (call-events.md §3.1)
		if et != nil {
			if ev := a.receiveCallEvent(et, &w, key, fromHex, l.RightsIn(c, peer, w.R).Moderate, g, now); ev != nil {
				evs = append(evs, *ev)
			}
			sev, spost := a.gc.takeStash()
			evs = append(evs, sev...)
			post = append(post, spost...)
		}
	}
	a.gc.mu.Unlock()
	for _, ev := range evs {
		a.emitGroup(ev)
	}
	for _, f := range post {
		f()
	}
	if len(announce) > 0 {
		a.callSend(ctx, [][32]byte{from}, callWire{V: 1, K: "rcfg", G: w.G, R: w.R, C: w.C, S: switchesWire(announce)})
	}
	return true
}

// coordinatorIn reports whether the peer ID a call names as its coordinator is a member of the group.
func coordinatorIn(l *convlog.Log, c convlog.Conv, peer string) bool {
	raw, err := hex.DecodeString(peer)
	if err != nil || len(raw) != 32 {
		return false
	}
	return l.Participant(c, types.PeerID(raw))
}

// callPeerHex reports whether s is empty or a 32-byte peer ID in hex: the call layer's coordinator
// of a v2 announcement (empty from a v1 client, whose coordinator is the account).
func callPeerHex(s string) bool {
	if s == "" {
		return true
	}
	raw, err := hex.DecodeString(s)
	return err == nil && len(raw) == 32
}

// callNodeHex reports whether s is empty or a 32-byte node ID in hex: who started the call in a v2
// announcement (empty from a client that does not name the starter, whose sender is taken for it).
func callNodeHex(s string) bool {
	if s == "" {
		return true
	}
	raw, err := hex.DecodeString(s)
	return err == nil && len(raw) == 32
}

// memberNode reports whether s is the node ID of a member of the group: a keep-alive may name the
// starter of the call, but cannot pin it on a stranger.
func (a *App) memberNode(c convlog.Conv, s string) bool {
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != 32 || a.cfg.Groups == nil {
		return false
	}
	var want [32]byte
	copy(want[:], raw)
	for _, pub := range a.cfg.Groups.Members(c) {
		if convsync.NodeOf(pub) == want {
			return true
		}
	}
	return false
}
