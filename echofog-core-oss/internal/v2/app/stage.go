package app

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/call/stage"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// Stage in a voice room (docs/protocol/v2/stage.md, MSG-STAGE-1 part 1). This file is the app's side: the events hand, give, take
// and stage of the registry, who is a host by this node's own copy of the group log, the roster of the call, and the judge the
// call layer asks about every unit. The receiver is the judge; the rules themselves are in the package stage.

// ErrNoStage reports a stage action that this node may not do now (not a host, no such call, no such member).
var ErrNoStage = errors.New("app: no stage")

const (
	// stageVersion is the `sv` this build announces.
	stageVersion = 1
	// maxStageSV bounds the members whose sv is kept per call.
	maxStageSV = 512
	// stageAnswerEvery is how often a host answers one member with the roster (on sight, `sn`/`sr`).
	stageAnswerEvery = 10 * time.Second
	// stageCoalesce is how long the issuer gathers changes into one roster (stage.md §3.3).
	stageCoalesce = 500 * time.Millisecond
)

// registerStage adds the types of the stage.
func registerStage(r *eventRegistry) {
	r.switches["stage"] = true
	// The four kinds. Who and the switch are judged by the handlers themselves, not by the registry: the host is read from the
	// receiver's own copy of the log and a confirmed starter (U1), and `stage` with m=0 is exempt from the switch (stage.md §10).
	decode := func(max int) func(w *callWire) (callPayload, bool) {
		return func(w *callWire) (callPayload, bool) {
			if len(w.E) == 0 || len(w.E) > max {
				return callPayload{}, false
			}
			return callPayload{Raw: w.E}, true
		}
	}
	fill := func(*GroupEvent, callPayload) {}
	r.register(eventType{Kind: "hand", Screen: "callhand", Size: 512, Burst: 1, Window: 5 * time.Second, Who: whoMember,
		NeverJournal: true, Decode: decode(256), Fill: fill, Stateful: stageOnHand})
	r.register(eventType{Kind: "give", Screen: "callstage", Size: 512, Burst: 10, Window: 10 * time.Second, Who: whoMember,
		NeverJournal: true, Decode: decode(256), Fill: fill, Stateful: func(a *App, p callPayload, w *callWire, key, from string, g *gcall, now time.Time) ([]GroupEvent, []func()) {
			return stageOnGiveTake(a, p, w, key, from, g, now, true)
		}})
	r.register(eventType{Kind: "take", Screen: "callstage", Size: 512, Burst: 10, Window: 10 * time.Second, Who: whoMember,
		NeverJournal: true, Decode: decode(256), Fill: fill, Stateful: func(a *App, p callPayload, w *callWire, key, from string, g *gcall, now time.Time) ([]GroupEvent, []func()) {
			return stageOnGiveTake(a, p, w, key, from, g, now, false)
		}})
	// the outer rate of `stage` is a flood guard only: the exact rate (5 per 10 s for a new epoch, repeats not counted) is the state's
	r.register(eventType{Kind: "stage", Screen: "callstage", Size: maxCallWire, Burst: 64, Window: 10 * time.Second, Who: whoMember,
		NeverJournal: true, Decode: decode(maxCallWire), Fill: fill, Stateful: stageOnStage})
}

// StageGate is what the app drives in the call layer: the judge of who may speak, the signed-only rule, and the gate of the
// local microphone. The call layer forgets all three when the call is left (stage.md §6.3, M6).
type StageGate interface {
	// StageOn reports whether the call layer took the stage: false while the node is not in the call yet (it is asked again later)
	StageOn(callID string, judge func(device [32]byte) bool) bool
	// StageHold installs the judge alone, without the signed rule, for the hold of a late entry (stage.md §4.3): the first 3 s in a call
	// whose host has not been heard. It reports whether the call layer took it.
	StageHold(callID string, judge func(device [32]byte) bool) bool
	StageOff(callID string)
	StageMute(callID string, muted bool)
}

type stageGateHolder struct{ g StageGate }

// SetStageGate sets the call layer's side (nil: none).
func (a *App) SetStageGate(g StageGate) { a.stg.Store(&stageGateHolder{g: g}) }

func (a *App) stageGate() StageGate {
	if h := a.stg.Load(); h != nil {
		return h.g
	}
	return nil
}

type deviceResolver struct {
	f func(device [32]byte) ([32]byte, bool)
}

// SetDeviceResolver sets how a call peer (a device) is mapped to the account behind it; without one a device equal to the node
// ID or the peer ID of a member of the group is that member's.
func (a *App) SetDeviceResolver(f func(device [32]byte) ([32]byte, bool)) {
	a.stdev.Store(&deviceResolver{f: f})
}

// stageCall is the stage of one call at this node. Guarded by gc.mu.
type stageCall struct {
	st        *stage.State
	hands     *stage.Hands
	answers   *stage.Limiter
	confirmed bool                      // the starter in g.From is authenticated (U1)
	snap      atomic.Pointer[stageSnap] // what the judge reads without the call book's lock (review of the core)
	sv        map[string]bool           // accounts that announced sv
	gateOn    bool
	holdOn    bool // the judge was installed alone, for the hold of a late entry
	muted     bool
	myHand    bool
	// the issuer's draft: changes that arrive within stageCoalesce make one roster
	draftOn    bool
	draftSp    []string
	draftMode  uint8
	draftTimer bool
}

func (g *gcall) stg() *stageCall {
	if g.stage == nil {
		g.stage = &stageCall{st: stage.New(), hands: stage.NewHands(), answers: stage.NewLimiter(), sv: map[string]bool{}}
	}
	return g.stage
}

func b64Peer(d [32]byte) string { return base64.RawURLEncoding.EncodeToString(d[:]) }

func decodeDevice(s string) ([32]byte, bool) {
	var d [32]byte
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(b) != 32 {
		return d, false
	}
	copy(d[:], b)
	return d, true
}

// stageScans counts the scans of a group's members that the judge's lookups made (a test reads it: a flood must not cost one per unit).
var stageScans atomic.Int64

// accountOf maps a device to the account behind it.
func (a *App) accountOf(c convlog.Conv, device [32]byte) (string, bool) {
	if h := a.stdev.Load(); h != nil && h.f != nil {
		if n, ok := h.f(device); ok {
			return hex.EncodeToString(n[:]), true
		}
	}
	if a.cfg.Groups == nil {
		return "", false
	}
	stageScans.Add(1)
	for _, pub := range a.cfg.Groups.Members(c) {
		n := convsync.NodeOf(pub)
		if device == n || device == [32]byte(types.PeerPubKeyToID(types.PeerPublicKey(pub))) {
			return hex.EncodeToString(n[:]), true
		}
	}
	return "", false
}

// accountDevices are the call peers (hex) an account can be in a call with: its node ID and the peer ID of its key (see accountOf).
func (a *App) accountDevices(group, acct string) []string {
	out := []string{acct}
	if p, ok := a.stagePeerOf(convlog.Group(group), acct); ok {
		if h := p.String(); h != acct {
			out = append(out, h)
		}
	}
	return out
}

// stagePeerOf is the account's peer ID in the group's log.
func (a *App) stagePeerOf(c convlog.Conv, nodeHex string) (types.PeerID, bool) {
	raw, err := hex.DecodeString(nodeHex)
	if err != nil || len(raw) != 32 || a.cfg.Groups == nil {
		return types.PeerID{}, false
	}
	var want [32]byte
	copy(want[:], raw)
	stageScans.Add(1)
	for _, pub := range a.cfg.Groups.Members(c) {
		if convsync.NodeOf(pub) == want {
			return types.PeerPubKeyToID(types.PeerPublicKey(pub)), true
		}
	}
	return types.PeerID{}, false
}

// stageRole is who nodeHex is at this node, by its own copy of the log: the starter only when confirmed (U1) and still in the
// call, a moderator while the room's rights say so and it may speak. Call with gc.mu held.
func (a *App) stageRole(g *gcall, room, nodeHex string, group string) stage.Role {
	sc := g.stg()
	if sc.confirmed && g.From == nodeHex {
		if _, in := g.in[nodeHex]; in {
			return stage.RoleStarter
		}
	}
	if a.cfg.Convs == nil {
		return stage.RoleNone
	}
	l := a.cfg.Convs.Log()
	c := convlog.Group(group)
	peer, ok := a.stagePeerOf(c, nodeHex)
	if !ok || l.Open(c) != nil || !l.Participant(c, peer) {
		return stage.RoleNone
	}
	rt := l.RightsIn(c, peer, room)
	if rt.Moderate && rt.Voice {
		if _, in := g.in[nodeHex]; in {
			return stage.RoleModerator
		}
	}
	return stage.RoleNone
}

func stageKey(key string) (group, room string) {
	group, room, _ = strings.Cut(key, "\x00")
	return
}

// hostAccounts are the accounts in the call that are hosts. Call with gc.mu held.
func (a *App) hostAccounts(g *gcall, key string) []string {
	group, room := stageKey(key)
	var out []string
	for n := range g.in {
		if a.stageRole(g, room, n, group) != stage.RoleNone {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

// hostPeers are the devices named in a roster that belong to an account that is a host: they are speakers by §2 and a roster must not
// name them. Call with gc.mu held.
func (a *App) hostPeers(g *gcall, key string, sp []string) []string {
	group, room := stageKey(key)
	var out []string
	for _, p := range sp {
		if d, ok := decodeDevice(p); ok {
			if acct, ok := a.accountOf(convlog.Group(group), d); ok && a.stageRole(g, room, acct, group) != stage.RoleNone {
				out = append(out, p)
			}
		}
	}
	return out
}

// stageSnap is what the judge needs from the call book, copied: the judge runs in the media path and under the call layer's lock, so
// it must never wait for the call book (a lock-order deadlock otherwise).
type stageSnap struct {
	group, room string
	starter     string          // the confirmed starter, if it is in the call
	inCall      map[string]bool // accounts in the call
	signed      map[string]bool // accounts that announced a signing key
	hostCand    map[string]bool // accounts that were hosts when the snapshot was made (the judge confirms them against the live rights)
	hostInCall  bool
	devAcct     map[[32]byte]string     // every device of every member of the group -> account (hex), built once: an unknown device is a stranger, found without a scan
	peers       map[string]types.PeerID // account (hex) -> peer ID in the log
}

// snapAccount is the account behind a device, by the snapshot's maps (the device resolver of the call layer is asked after them). A
// device that is in neither is not a member: no scan of the group is made for it, whatever a forged Broadcaster names.
func (a *App) snapAccount(sn *stageSnap, device [32]byte) (string, bool) {
	if acct, ok := sn.devAcct[device]; ok {
		return acct, true
	}
	if h := a.stdev.Load(); h != nil && h.f != nil {
		if n, ok := h.f(device); ok {
			return hex.EncodeToString(n[:]), true
		}
	}
	return "", false
}

// snapPeer is the account's peer ID in the group's log.
func (a *App) snapPeer(sn *stageSnap, acct string) (types.PeerID, bool) {
	p, ok := sn.peers[acct]
	return p, ok
}

// stageMembers maps every device of every member of a group to its account, once.
func (a *App) stageMembers(c convlog.Conv, sn *stageSnap) {
	sn.devAcct, sn.peers = map[[32]byte]string{}, map[string]types.PeerID{}
	if a.cfg.Groups == nil {
		return
	}
	stageScans.Add(1)
	for _, pub := range a.cfg.Groups.Members(c) {
		n := convsync.NodeOf(pub)
		h := hex.EncodeToString(n[:])
		sn.devAcct[n] = h
		sn.devAcct[[32]byte(types.PeerPubKeyToID(types.PeerPublicKey(pub)))] = h
		sn.peers[h] = types.PeerPubKeyToID(types.PeerPublicKey(pub))
	}
}

// stageRefresh rebuilds the snapshot of the judge. Call with gc.mu held.
func (a *App) stageRefresh(g *gcall, key string) {
	sc := g.stg()
	group, room := stageKey(key)
	sn := &stageSnap{group: group, room: room, inCall: make(map[string]bool, len(g.in)), signed: make(map[string]bool, len(g.sign))}
	for n := range g.in {
		sn.inCall[n] = true
	}
	for n := range g.sign {
		sn.signed[n] = true
	}
	if sc.confirmed && sn.inCall[g.From] {
		sn.starter = g.From
	}
	a.stageMembers(convlog.Group(group), sn)
	hosts := a.hostAccounts(g, key)
	sn.hostCand = make(map[string]bool, len(hosts))
	for _, h := range hosts {
		sn.hostCand[h] = true
	}
	sn.hostInCall = len(hosts) > 0
	sc.snap.Store(sn)
}

// snapRole is who an account is by the snapshot and the live rights of the log.
func (a *App) snapRole(sn *stageSnap, acct string) stage.Role {
	if sn.starter != "" && sn.starter == acct {
		return stage.RoleStarter
	}
	if !sn.hostCand[acct] || !sn.inCall[acct] || a.cfg.Convs == nil {
		return stage.RoleNone // not a host when the snapshot was made: a moderator made since is heard after the next refresh (fail closed)
	}
	c := convlog.Group(sn.group)
	peer, ok := a.snapPeer(sn, acct)
	if !ok {
		return stage.RoleNone
	}
	l := a.cfg.Convs.Log()
	if l.Open(c) != nil || !l.Participant(c, peer) {
		return stage.RoleNone
	}
	if rt := l.RightsIn(c, peer, sn.room); rt.Moderate && rt.Voice {
		return stage.RoleModerator
	}
	return stage.RoleNone
}

// stageJudge is the judge of a call's stage: it reads the state of the stage (its own lock) and the snapshot, never the call book.
func (a *App) stageJudge(sc *stageCall) func(device [32]byte) bool {
	return func(device [32]byte) bool {
		sn := sc.snap.Load()
		if sn == nil {
			return !sc.st.InStage() // no snapshot yet: a stage is closed, an open call is open
		}
		now := a.nowT()
		if sc.st.Everyone(now, sn.hostInCall) {
			return true // an open call, no hold: one comparison per unit
		}
		peer := b64Peer(device)
		acct, known := a.snapAccount(sn, device)
		hostPeer := known && sn.signed[acct] && a.snapRole(sn, acct) != stage.RoleNone // U2: a second device is held to the account's key by the signature
		ok := sc.st.Allow(peer, hostPeer, true, now)
		if !ok && !sc.st.InStage() && sc.st.Held().N == 0 {
			ok = sc.st.Allow(peer, hostPeer, sn.hostInCall, now)
		}
		if ok && sc.st.InStage() && known && a.cfg.Convs != nil {
			// a speaker muted or blocked by the group's rights is not heard, exactly as in an open call
			c := convlog.Group(sn.group)
			if p, found := a.snapPeer(sn, acct); found && !a.cfg.Convs.Log().RightsIn(c, p, sn.room).Voice {
				ok = false
			}
		}
		return ok
	}
}

func (a *App) selfDevice() string { return b64Peer([32]byte(a.callPeer())) }

// ---- what a node announces ----------------------------------------------------------------------------------------------------

// stageSV is the `sv` of this node: it can judge and obey a stage when it has a gate and a signing key. It asks the call layer, so it is
// called without the call book's lock.
func (a *App) stageSV(callID string) int {
	if a.stageGate() != nil && a.signAnnounce(callID) != "" {
		return stageVersion
	}
	return 0
}

// stageAnnounce is the stage members of this node's own `call` and `alive`. Call with gc.mu held.
func (a *App) stageAnnounce(g *gcall, key string) (sn uint32, sm *int, sr string) {
	sc := g.stg()
	held := sc.st.Held()
	if held.N > 0 {
		sn, sr = held.N, held.Hash()
	}
	group, room := stageKey(key)
	if a.stageRole(g, room, a.selfNodeHex(), group) != stage.RoleNone {
		m := 0
		if sc.st.InStage() {
			m = 1
		}
		sm = &m
	}
	return
}

// noteStageMembers reads sv from a member's announcement and, from a host's, sm. It returns what to do after the lock is released.
// Call with gc.mu held. isNew says the member just announced itself in the call.
func (a *App) noteStageMembers(g *gcall, key string, w *callWire, fromHex string, isNew bool, now time.Time) []func() {
	sc := g.stg()
	if _, known := sc.sv[fromHex]; known || len(sc.sv) < maxStageSV {
		sc.sv[fromHex] = w.SV == stageVersion
	}
	group, room := stageKey(key)
	role := a.stageRole(g, room, fromHex, group)
	var post []func()
	callID := g.CallID
	if w.SM != nil && role != stage.RoleNone && (*w.SM == 0 || *w.SM == 1) {
		wasStage := sc.st.InStage()
		sc.st.NoteSM(uint8(*w.SM))
		if sc.st.InStage() != wasStage {
			post = append(post, func() { a.stageSync(callID) })
		}
	}
	if fromHex == a.selfNodeHex() {
		return post
	}
	self := a.stageRole(g, room, a.selfNodeHex(), group)
	if self != stage.RoleNone && sc.st.InStage() {
		held := sc.st.Held()
		behind := w.SN < held.N
		split := w.K == "alive" && w.SN == held.N && held.N > 0 && w.SR != "" && w.SR != held.Hash()
		if (isNew || behind || split) && sc.answers.Allow(fromHex, 1, stageAnswerEvery, now) {
			raw, _ := hex.DecodeString(fromHex)
			var to [32]byte
			copy(to[:], raw)
			groupID, roomID := group, room
			post = append(post, func() { a.sendStage(context.Background(), groupID, roomID, callID, [][32]byte{to}, held) })
		}
	}
	return post
}

// confirmStarter pins the starter of a call when this node makes the record from the `call` of the starter itself (an authenticated
// sender), or from an announcement the door vouches for (U1). It is done once, when the record is made, and never for a record that
// exists: a starter learned from the `f` of an `alive` is a claim, and a later `call` of a member does not turn it into one. A node
// that missed the start therefore has no confirmed starter, and its hosts are the moderators. Call with gc.mu held.
func (a *App) confirmStarter(g *gcall, w *callWire, fromHex string) {
	if w.K == "call" && (w.F == "" || w.F == fromHex) || g.door.on {
		g.stg().confirmed = true
	}
}

// ---- the receiver: events -----------------------------------------------------------------------------------------------------

func stageEvent(group, room, callID, phase string, sc *stageCall) GroupEvent {
	held := sc.st.Held()
	mode := "open"
	if sc.st.InStage() {
		mode = "stage"
	}
	return GroupEvent{Kind: "callstage", Group: group, Room: room, CallID: callID, Phase: phase, Mode: mode, Epoch: held.N, Speakers: held.Sp}
}

func stageOnHand(a *App, p callPayload, w *callWire, key, from string, g *gcall, now time.Time) ([]GroupEvent, []func()) {
	up, ok := stage.ParseHand(p.Raw)
	if !ok {
		return nil, nil
	}
	group, room := stageKey(key)
	if a.stageRole(g, room, a.selfNodeHex(), group) == stage.RoleNone {
		return nil, nil // not meant for a node that is not a host: the judge, S-8
	}
	if !a.gc.switchOn(key, "stage") {
		return nil, nil
	}
	sc := g.stg()
	if up {
		if !sc.hands.Raise(from, now) {
			return nil, nil
		}
	} else {
		sc.hands.Lower(from)
	}
	return []GroupEvent{{Kind: "callhand", Group: w.G, Room: w.R, CallID: w.C, From: from, Up: up}}, nil
}

// issuerHere says whether this node is the issuer of rosters now: the confirmed starter in the call, or, when it is not, the
// moderator with the smallest account ID (stage.md §4.1, §4.2). Call with gc.mu held.
func (a *App) issuerHere(g *gcall, key string, now time.Time) bool {
	group, room := stageKey(key)
	self := a.selfNodeHex()
	role := a.stageRole(g, room, self, group)
	if role == stage.RoleStarter {
		return true
	}
	if role != stage.RoleModerator || a.starterPresent(g, now) {
		return false
	}
	for _, h := range a.hostAccounts(g, key) {
		if h < self {
			return false
		}
	}
	return true
}

// starterPresent says whether the confirmed starter is in the call and has announced lately.
func (a *App) starterPresent(g *gcall, now time.Time) bool {
	if !g.stg().confirmed {
		return false
	}
	t, in := g.in[g.From]
	return in && now.Sub(time.Unix(t, 0)) <= callAliveFor
}

func stageOnGiveTake(a *App, p callPayload, w *callWire, key, from string, g *gcall, now time.Time, give bool) ([]GroupEvent, []func()) {
	peer, _, ok := stage.ParseGiveTake(p.Raw)
	if !ok || !a.gc.switchOn(key, "stage") {
		return nil, nil
	}
	group, room := stageKey(key)
	if a.stageRole(g, room, from, group) == stage.RoleNone || !a.issuerHere(g, key, now) {
		return nil, nil // a request from a host, to the issuer only; anything else changes nothing
	}
	evs, post, _ := a.stageIssue(g, key, now, func(sp []string) []string { return a.mutateSpeakers(g, group, sp, peer, give) }, nil)
	return evs, post
}

// mutateSpeakers adds or removes one peer. A peer is added only if it is announced in the call with a signing key (§3.3).
func (a *App) mutateSpeakers(g *gcall, group string, sp []string, peer string, give bool) []string {
	out := make([]string, 0, len(sp)+1)
	for _, s := range sp {
		if s != peer {
			out = append(out, s)
		}
	}
	if !give {
		return out
	}
	dev, ok := decodeDevice(peer)
	if !ok || len(out) >= stage.MaxSpeakers {
		return sp
	}
	acct, ok := a.accountOf(convlog.Group(group), dev)
	if !ok {
		return sp
	}
	if _, in := g.in[acct]; !in {
		return sp
	}
	if _, signs := g.sign[acct]; !signs {
		return sp
	}
	if a.stageRole(g, g.Room, acct, group) != stage.RoleNone { // a host's device is a speaker by itself
		return sp
	}
	return append(out, peer)
}

// stageIssue builds the next roster and sends it, after the coalescing window. Call with gc.mu held.
func (a *App) stageIssue(g *gcall, key string, now time.Time, change func(sp []string) []string, mode *uint8) ([]GroupEvent, []func(), error) {
	sc := g.stg()
	held := sc.st.Held()
	if mode == nil && held.M != 1 && !sc.draftOn {
		return nil, nil, ErrNoStage // a word is given on a stage only
	}
	if !sc.draftOn {
		sc.draftSp, sc.draftMode = held.Sp, held.M
	}
	sp := change(sc.draftSp)
	m := sc.draftMode
	if mode != nil {
		m = *mode
	}
	sc.draftOn, sc.draftSp, sc.draftMode = true, sp, m
	callID := g.CallID
	if a.cfg.StageCoalesce < 0 {
		return a.stageFlush(g, key, now)
	}
	if !sc.draftTimer {
		sc.draftTimer = true
		wait := stageCoalesce
		if a.cfg.StageCoalesce > 0 {
			wait = a.cfg.StageCoalesce
		}
		time.AfterFunc(wait, func() { a.stageFlushLater(key, callID) })
	}
	return nil, nil, nil
}

func (a *App) stageFlushLater(key, callID string) {
	a.gc.mu.Lock()
	g := a.gc.live(key, a.nowT())
	if g == nil || g.CallID != callID {
		a.gc.mu.Unlock()
		return
	}
	evs, post, _ := a.stageFlush(g, key, a.nowT())
	a.gc.mu.Unlock()
	a.stageFinish(evs, post)
}

// stageFlush issues the drafted roster. Call with gc.mu held.
func (a *App) stageFlush(g *gcall, key string, now time.Time) ([]GroupEvent, []func(), error) {
	sc := g.stg()
	sp, m := sc.draftSp, sc.draftMode
	sc.draftOn, sc.draftSp, sc.draftTimer = false, nil, false
	group, room := stageKey(key)
	role := a.stageRole(g, room, a.selfNodeHex(), group)
	held := sc.st.Held()
	if role == stage.RoleNone || held.N >= stage.MaxEpoch {
		return nil, nil, ErrNoStage
	}
	if sameSet(sp, held.Sp) && m == held.M {
		return nil, nil, nil
	}
	r := stage.Roster{N: held.N + 1, M: m, Sp: sp}
	wasSpeaker := a.selfIsSpeaker(g, key)
	if sc.st.Apply(stage.Sender{ID: a.selfNodeHex(), Role: role}, r, stage.Context{HostPeers: a.hostPeers(g, key, sp)}, now) == stage.Dropped {
		return nil, nil, ErrEventTooFast // the issuer's own rate (5 new epochs in 10 s) or a roster the rules refuse: the host is told, not left with a given word that never came
	}
	evs, post := a.afterRoster(g, key, group, room, held, wasSpeaker, true)
	return evs, post, nil
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]bool{}
	for _, s := range a {
		m[s] = true
	}
	for _, s := range b {
		if !m[s] {
			return false
		}
	}
	return true
}

// removes says whether next takes the word from somebody who has it in prev, or ends the stage.
func removes(prev, next stage.Roster) bool {
	if prev.M == 1 && next.M == 0 {
		return true
	}
	keep := map[string]bool{}
	for _, s := range next.Sp {
		keep[s] = true
	}
	for _, s := range prev.Sp {
		if !keep[s] {
			return true
		}
	}
	return false
}

// afterRoster is what follows a roster that applied: hands of the new speakers go down, the screen and the gate hear of it, and when
// this node issued it, everybody gets it (a removal three times). Call with gc.mu held.
func (a *App) afterRoster(g *gcall, key, group, room string, prev stage.Roster, wasSpeaker, issued bool) ([]GroupEvent, []func()) {
	sc := g.stg()
	held := sc.st.Held()
	callID := g.CallID
	for _, p := range held.Sp {
		if d, ok := decodeDevice(p); ok {
			if acct, ok := a.accountOf(convlog.Group(group), d); ok {
				sc.hands.Lower(acct)
			}
		}
	}
	evs := []GroupEvent{stageEvent(group, room, callID, "roster", sc)}
	isSpeaker := a.selfIsSpeaker(g, key)
	if isSpeaker != wasSpeaker {
		phase := "taken"
		if isSpeaker {
			phase = "given"
			sc.myHand = false
		}
		evs = append(evs, GroupEvent{Kind: "callyou", Group: group, Room: room, CallID: callID, Phase: phase})
	}
	post := []func(){func() { a.stageSync(callID) }}
	if issued {
		to := callNodes(g.in, a.selfNodeHex())
		repeats := removes(prev, held) && a.cfg.StageCoalesce >= 0
		post = append(post, func() {
			a.sendStage(context.Background(), group, room, callID, to, held)
			if repeats {
				for _, d := range []time.Duration{500 * time.Millisecond, 2 * time.Second} {
					time.AfterFunc(d, func() { a.sendStage(context.Background(), group, room, callID, to, held) })
				}
			}
		})
	}
	return evs, post
}

// selfIsSpeaker says whether this node's own device may speak: a host, or named in the roster. Call with gc.mu held.
func (a *App) selfIsSpeaker(g *gcall, key string) bool {
	group, room := stageKey(key)
	if a.stageRole(g, room, a.selfNodeHex(), group) != stage.RoleNone {
		return true
	}
	return g.stg().st.Speaker(a.selfDevice())
}

func stageOnStage(a *App, p callPayload, w *callWire, key, from string, g *gcall, now time.Time) ([]GroupEvent, []func()) {
	r, ok := stage.ParseStage(p.Raw)
	if !ok {
		return nil, nil
	}
	group, room := stageKey(key)
	role := a.stageRole(g, room, from, group)
	if role == stage.RoleNone {
		return nil, nil // not a host by this node's own copy of the log (T4, T17)
	}
	if r.M == 1 && !a.gc.switchOn(key, "stage") {
		return nil, nil // a stage that is off cannot be started; one that ends is exempt from the switch (§10)
	}
	sc := g.stg()
	prev := sc.st.Held()
	wasSpeaker := a.selfIsSpeaker(g, key)
	if sc.st.Apply(stage.Sender{ID: from, Role: role}, r, stage.Context{HostPeers: a.hostPeers(g, key, r.Sp)}, now) == stage.Dropped {
		return nil, nil
	}
	return a.afterRoster(g, key, group, room, prev, wasSpeaker, false)
}

// ---- the judge ----------------------------------------------------------------------------------------------------------------

// StageAllows is the judge: whether the unit of a broadcaster may be played now. A call with no stage plays everybody.
func (a *App) StageAllows(callID string, device [32]byte) bool {
	a.gc.mu.Lock()
	_, g := a.callByID(callID)
	if g == nil || g.stage == nil {
		a.gc.mu.Unlock()
		return true
	}
	sc := g.stage
	a.gc.mu.Unlock()
	return a.stageJudge(sc)(device)
}

// stageSync tells the call layer what the stage is now: the judge and the signed rule while it is on, the gate of the local
// microphone while this node is a listener, nothing when the stage is over.
func (a *App) stageSync(callID string) {
	a.gc.mu.Lock()
	key, g := a.callByID(callID)
	if g == nil {
		a.gc.mu.Unlock()
		return
	}
	sc := g.stg()
	a.stageRefresh(g, key)
	hostInCall := sc.snap.Load().hostInCall
	on := sc.st.InStage()
	muted := on && !a.selfIsSpeaker(g, key)
	prevOn, prevMuted := sc.gateOn, sc.muted
	a.gc.mu.Unlock()
	gate := a.stageGate()
	if gate == nil {
		return
	}
	applied, nowMuted := prevOn, prevMuted
	hold := !on && !prevOn && !sc.holdOn && !sc.st.Everyone(a.nowT(), hostInCall)
	if hold {
		// the hold of a late entry (§4.3): the judge alone, for the first 3 s in a call whose host has not been heard
		if gate.StageHold(callID, a.stageJudge(sc)) {
			a.gc.mu.Lock()
			sc.holdOn = true
			a.gc.mu.Unlock()
		}
		return
	}
	switch {
	case on:
		if !prevOn {
			applied = gate.StageOn(callID, a.stageJudge(sc)) // false while this node is not in the call yet: asked again when it enters
			if applied {
				a.gc.mu.Lock()
				sc.holdOn = false
				a.gc.mu.Unlock()
			}
		}
		if applied && (!prevOn || muted != prevMuted) {
			gate.StageMute(callID, muted)
			nowMuted = muted
		}
	case prevOn:
		gate.StageOff(callID)
		applied, nowMuted = false, false
	}
	a.gc.mu.Lock()
	sc.gateOn, sc.muted = applied, nowMuted
	a.gc.mu.Unlock()
}

// stageGone is what follows the end of a call or this node's leaving it: the gate is closed and nothing is kept.
func (a *App) stageGone(callID string) {
	if gate := a.stageGate(); gate != nil && callID != "" {
		gate.StageOff(callID)
	}
}

// stageSwitchedOff puts a call into open when the room's switch `stage` was turned off, without waiting for a message (S-2).
// Call with gc.mu held; it returns the events and what to run after the lock.
func (a *App) stageSwitchedOff(g *gcall, key string) ([]GroupEvent, []func()) {
	if g == nil || g.stage == nil {
		return nil, nil
	}
	sc := g.stage
	if !sc.st.InStage() && sc.st.Held().N == 0 {
		return nil, nil
	}
	sc.st.Reset()
	sc.hands.Clear()
	sc.draftOn = false
	group, room := stageKey(key)
	callID := g.CallID
	return []GroupEvent{stageEvent(group, room, callID, "mode", sc)}, []func(){func() { a.stageSync(callID) }}
}

// stageMutedNow says whether this node is a listener in a stage now (a listener's core does not whisper, stage.md §6.1).
func (a *App) stageMutedNow(callID string) bool {
	a.gc.mu.Lock()
	defer a.gc.mu.Unlock()
	_, g := a.callByID(callID)
	return g != nil && g.stage != nil && g.stage.muted
}

// ---- sending ----------------------------------------------------------------------------------------------------------------------

func (a *App) sendStage(ctx context.Context, group, room, callID string, to [][32]byte, r stage.Roster) {
	if len(to) == 0 {
		return
	}
	a.callSend(ctx, to, callWire{V: 1, K: "stage", G: group, R: room, C: callID, E: stage.EncodeStage(r)})
}

// ---- the screen's calls -----------------------------------------------------------------------------------------------------------

// StageView is what the screen shows of a stage.
type StageView struct {
	Mode     string // "open" or "stage"
	Epoch    uint32
	Speakers []string            // call peers, base64url
	Hands    []string            // accounts (hex) with a hand up, first raised first (hosts only)
	Host     bool                // this node is a host
	Speaker  bool                // this node may speak
	Waiting  bool                // in stage with no roster yet
	Without  []string            // accounts (hex) that cannot be on the stage: no sv or no signing key (hosts only)
	Hosts    []string            // accounts (hex) in the call that are hosts, for every screen: a host is a speaker without being in the roster
	Devices  map[string][]string // account (hex) -> the call peers (hex) it can be in the call with, for the accounts in Hands and Without
	Unsigned bool                // the coordinator of the call cannot sign, so the stage is mute: the screen says why (stage.md §6.3, U3a)
}

// StageInfo is the stage of a call this node knows.
func (a *App) StageInfo(group, room string) (StageView, bool) {
	v, callID, ok := a.stageInfo(group, room)
	if ok && v.Mode == "stage" {
		if gt, can := a.stageGate().(interface{ StageUnsigned(callID string) bool }); can {
			v.Unsigned = gt.StageUnsigned(callID)
		}
	}
	return v, ok
}

func (a *App) stageInfo(group, room string) (StageView, string, bool) {
	a.gc.mu.Lock()
	defer a.gc.mu.Unlock()
	key := callKey(group, room)
	g := a.gc.live(key, a.nowT())
	if g == nil {
		return StageView{}, "", false
	}
	sc := g.stg()
	held := sc.st.Held()
	v := StageView{Mode: "open", Epoch: held.N, Speakers: held.Sp, Waiting: sc.st.Waiting()}
	if sc.st.InStage() {
		v.Mode = "stage"
	}
	v.Host = a.stageRole(g, room, a.selfNodeHex(), group) != stage.RoleNone
	v.Speaker = a.selfIsSpeaker(g, key)
	v.Hosts = a.hostAccounts(g, key)
	v.Devices = map[string][]string{}
	for _, h := range v.Hosts {
		v.Devices[h] = a.accountDevices(group, h)
	}
	if v.Host {
		v.Hands = sc.hands.Order(a.nowT())
		self := a.selfNodeHex()
		for n := range g.in {
			if n == self {
				continue
			}
			if _, signs := g.sign[n]; !sc.sv[n] || !signs {
				v.Without = append(v.Without, n)
			}
		}
		sort.Strings(v.Without)
		for _, list := range [][]string{v.Hands, v.Without} {
			for _, acct := range list {
				v.Devices[acct] = a.accountDevices(group, acct)
			}
		}
	}
	return v, g.CallID, true
}

func (a *App) stageCallFor(group, room, callID string) (*gcall, string, error) {
	if room == "" || callID == "" {
		return nil, "", ErrNoStage
	}
	key := callKey(group, room)
	g := a.gc.live(key, a.nowT())
	if g == nil || g.CallID != callID {
		return nil, "", ErrNoCall
	}
	if _, in := g.in[a.selfNodeHex()]; !in {
		return nil, "", ErrNoCall
	}
	return g, key, nil
}

func (a *App) stageFinish(evs []GroupEvent, post []func()) {
	for _, ev := range evs {
		a.emitGroup(ev)
	}
	for _, f := range post {
		f()
	}
}

// StageSetMode switches the stage on or off (a host).
func (a *App) StageSetMode(ctx context.Context, group, room, callID string, on bool) error {
	if _, _, err := a.callEnv(group, room); err != nil {
		return err
	}
	now := a.nowT()
	a.gc.mu.Lock()
	g, key, err := a.stageCallFor(group, room, callID)
	if err != nil {
		a.gc.mu.Unlock()
		return err
	}
	if a.stageRole(g, room, a.selfNodeHex(), group) == stage.RoleNone {
		a.gc.mu.Unlock()
		return ErrNoStage
	}
	if on && !a.gc.switchOn(key, "stage") {
		a.gc.mu.Unlock()
		return ErrEventOff
	}
	sc := g.stg()
	if sc.st.InStage() == on {
		a.gc.mu.Unlock()
		return nil
	}
	m := uint8(0)
	if on {
		m = 1
	}
	sc.draftOn, sc.draftSp, sc.draftMode = true, sc.st.Held().Sp, m
	evs, post, err := a.stageFlush(g, key, now)
	a.gc.mu.Unlock()
	a.stageFinish(evs, post)
	return err
}

// StageGive gives the word to a call peer (a host).
func (a *App) StageGive(ctx context.Context, group, room, callID, peer string) error {
	return a.stageGiveTake(ctx, group, room, callID, peer, true)
}

// StageTake takes the word back (a host).
func (a *App) StageTake(ctx context.Context, group, room, callID, peer string) error {
	return a.stageGiveTake(ctx, group, room, callID, peer, false)
}

func (a *App) stageGiveTake(ctx context.Context, group, room, callID, peer string, give bool) error {
	if _, _, err := a.callEnv(group, room); err != nil {
		return err
	}
	if !stage.WellFormedPeer(peer) {
		return ErrNoStage
	}
	now := a.nowT()
	a.gc.mu.Lock()
	g, key, err := a.stageCallFor(group, room, callID)
	if err != nil {
		a.gc.mu.Unlock()
		return err
	}
	if a.stageRole(g, room, a.selfNodeHex(), group) == stage.RoleNone || !g.stg().st.InStage() {
		a.gc.mu.Unlock()
		return ErrNoStage
	}
	if !a.gc.switchOn(key, "stage") {
		a.gc.mu.Unlock()
		return ErrEventOff
	}
	if a.issuerHere(g, key, now) {
		evs, post, err := a.stageIssue(g, key, now, func(sp []string) []string { return a.mutateSpeakers(g, group, sp, peer, give) }, nil)
		a.gc.mu.Unlock()
		a.stageFinish(evs, post)
		return err
	}
	// a moderator asks the starter, who issues
	held := g.stg().st.Held()
	starter := g.From
	a.gc.mu.Unlock()
	raw, derr := hex.DecodeString(starter)
	if derr != nil || len(raw) != 32 {
		return ErrNoStage
	}
	var to [32]byte
	copy(to[:], raw)
	kind := "take"
	if give {
		kind = "give"
	}
	a.callSend(ctx, [][32]byte{to}, callWire{V: 1, K: kind, G: group, R: room, C: callID, E: stage.EncodeGiveTake(peer, held.N)})
	return nil
}

// StageHand raises or lowers this node's hand (a listener). It goes to the hosts it knows and to nobody else (S-8).
func (a *App) StageHand(ctx context.Context, group, room, callID string, up bool) error {
	if _, _, err := a.callEnv(group, room); err != nil {
		return err
	}
	now := a.nowT()
	self := a.selfNodeHex()
	a.gc.mu.Lock()
	g, key, err := a.stageCallFor(group, room, callID)
	if err != nil {
		a.gc.mu.Unlock()
		return err
	}
	if a.stageRole(g, room, self, group) != stage.RoleNone {
		a.gc.mu.Unlock()
		return ErrNoStage // a host has the word already
	}
	if !a.gc.switchOn(key, "stage") {
		a.gc.mu.Unlock()
		return ErrEventOff
	}
	if !a.gc.rate().admit(key+"\x00hand\x00"+self, 1, 5*time.Second, now) {
		a.gc.mu.Unlock()
		return ErrEventTooFast
	}
	hosts := a.hostAccounts(g, key)
	if len(hosts) > 8 {
		hosts = hosts[:8]
	}
	g.stg().myHand = up
	a.gc.mu.Unlock()
	var to [][32]byte
	for _, h := range hosts {
		raw, derr := hex.DecodeString(h)
		if derr != nil || len(raw) != 32 || h == self {
			continue
		}
		var n [32]byte
		copy(n[:], raw)
		to = append(to, n)
	}
	e := `{"u":0}`
	if up {
		e = `{"u":1}`
	}
	a.callSend(ctx, to, callWire{V: 1, K: "hand", G: group, R: room, C: callID, E: []byte(e)})
	return nil
}

// stageGoneLater collects the call ids whose gate must be closed once the lock is released. Call with gc.mu held.
func (a *App) stageGoneLater(ids *[]string, g *gcall) {
	if g != nil && g.stage != nil && g.stage.gateOn {
		*ids = append(*ids, g.CallID)
	}
}

// callStageGate drives the call manager for a stage (stage.md §6): signed-only, the judge, the gate of the microphone. It acts only
// on the call this node is in.
type callStageGate struct{ c *Calls }

func (g callStageGate) StageOn(callID string, judge func(device [32]byte) bool) bool {
	if !g.c.cm.InCall(managerRoomID(callID)) {
		return false
	}
	g.c.cm.SetSignedOnly(true)
	g.c.cm.SetStageJudge(func(p types.PeerID) bool { return judge([32]byte(p)) })
	return true
}

func (g callStageGate) StageOff(callID string) {
	if !g.c.cm.InCall(managerRoomID(callID)) {
		return
	}
	g.c.cm.SetStageMuted(false)
	g.c.cm.SetStageJudge(nil)
	g.c.cm.SetSignedOnly(false)
}

// StageHold installs the judge alone, without the signed rule.
func (g callStageGate) StageHold(callID string, judge func(device [32]byte) bool) bool {
	if !g.c.cm.InCall(managerRoomID(callID)) {
		return false
	}
	g.c.cm.SetStageJudge(func(p types.PeerID) bool { return judge([32]byte(p)) })
	return true
}

// StageUnsigned says whether the coordinator of this node's call cannot sign (the stage is mute).
func (g callStageGate) StageUnsigned(callID string) bool {
	return g.c.cm.InCall(managerRoomID(callID)) && g.c.cm.StageUnsigned()
}

func (g callStageGate) StageMute(callID string, muted bool) {
	if g.c.cm.InCall(managerRoomID(callID)) {
		g.c.cm.SetStageMuted(muted)
	}
}

// EnableStage wires the stage of a voice room: the app tells the call layer who may speak, and the devices of the call are
// mapped to their accounts by the host.
func (c *Calls) EnableStage(a *App) {
	if a == nil {
		return
	}
	a.SetStageGate(callStageGate{c})
	if h, ok := c.host.(interface {
		NodeOfDevice(device [32]byte) ([32]byte, bool)
	}); ok {
		a.SetDeviceResolver(h.NodeOfDevice)
	}
}

// stageSilences says whether the call is in a stage in which this account may not speak: it is no host and no device of it is named
// in the roster. A whisper, like every other road of sound, is dropped for it. Call with gc.mu held.
func (a *App) stageSilences(g *gcall, key, nodeHex string) bool {
	if g == nil || g.stage == nil || !g.stage.st.InStage() {
		return false
	}
	group, room := stageKey(key)
	if a.stageRole(g, room, nodeHex, group) != stage.RoleNone {
		return false
	}
	for _, p := range g.stage.st.Held().Sp {
		if d, ok := decodeDevice(p); ok {
			if acct, ok := a.accountOf(convlog.Group(group), d); ok && acct == nodeHex {
				return false
			}
		}
	}
	return true
}
