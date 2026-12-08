package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/services/call/door"
	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// The door of a voice room in the app layer (MSG-KNOCK-1b, docs/protocol/v2/services.md §9.4). A call
// with a door has the bound id of door.CallID, only its starter announces it, and nobody is inside it but
// who the coordinator seated for a ticket. The coordinator is the call layer's (manager_door.go); this
// file is what knows the group: who may open, the knock and admit messages, the starter's id, the
// environment the coordinator asks, and what the screen is told.

var (
	// ErrNoDoor reports a door operation on a call that has no door, or that this node does not know.
	ErrNoDoor = errors.New("app: no such call with a door")
	// ErrNotOpener reports an answer to a knock from a member who may not open the door.
	ErrNotOpener = errors.New("app: only the starter or a moderator opens the door")
	// ErrDoorFull reports a closed room whose 64 seats are all taken: nobody more can be let in.
	ErrDoorFull = errors.New("app: the closed room is full (64 seats)")
)

const (
	// doorKnockWait is how long a knocker waits for an opener (services.md 9.4.7).
	doorKnockWait = 30 * time.Second
	// askRound is how long a round of asks waits before the next one (services.md 9.4.4a).
	askRound = 3 * time.Second
	// maxOpeners bounds whom a knock goes to.
	maxOpeners = 8
)

// DoorCalls is what the app needs of the call layer to knock: ask for a challenge, hand over a ticket.
type DoorCalls interface {
	DoorAsk(callID string, to []types.PeerID) error
	SetDoorTicket(callID string, ticket []byte) error
	// DoorSeatNodes and DoorNodeLeftGroup keep the seats in step with the group: a seat whose person is no
	// longer in the group, or may no longer speak in the room, goes at once (services.md 9.4.1 rule 7).
	DoorSeatNodes(callID string) [][32]byte
	DoorNodeLeftGroup(callID string, node [32]byte)
	// DoorCoordinator is the coordinator of the active call with this id as the call layer knows it, when this
	// node is in that call.
	DoorCoordinator(callID string) (types.PeerID, bool)
}

// doorCall is the door of one call as this node knows it.
type doorCall struct {
	on      bool
	salt    string // hex, 16 bytes
	starter string // hex node ID the id commits to
	knocks  *door.Knocks
	aliveD  []door.Alive // devices that named themselves as the coordinator in their own alive
}

type myKnock struct {
	group, room string
	at          time.Time
	offers      []door.Offer // the challenges of the asked devices that answered, with who issued each
	sent        bool         // the knock went out, carrying the offers collected until then
	admitted    bool         // a ticket came: the screen was told once
}

// doorRuntime is the app's door state outside any call record: what this node holds as a knocker, and
// the hooks the node wires in.
type doorRuntime struct {
	mu       sync.Mutex
	lim      *door.NodeLimiter
	mine     map[string]*myKnock // by call id
	calls    DoorCalls
	nodeOf   func(types.PeerID) ([32]byte, bool)
	after    func(time.Duration, func())
	waiting  time.Duration
	collect  time.Duration // how long a knocker collects challenges before it knocks; 0 is the default
	watching bool          // the sweep of rights is subscribed
}

func (d *doorRuntime) limiter(now func() time.Time) *door.NodeLimiter {
	if d.lim == nil {
		d.lim = door.NewNodeLimiter(now)
	}
	return d.lim
}

func (d *doorRuntime) wait() time.Duration {
	if d.waiting > 0 {
		return d.waiting
	}
	return doorKnockWait
}

// collectWindow is how long a knocker waits for the other asked devices after the first challenge (§9.4.4a).
const collectWindow = 3 * time.Second

func (d *doorRuntime) window() time.Duration {
	if d.collect > 0 {
		return d.collect
	}
	return collectWindow
}

func (d *doorRuntime) later(dt time.Duration, f func()) {
	if d.after != nil {
		d.after(dt, f)
		return
	}
	time.AfterFunc(dt, f)
}

// SetDoorCalls gives the app the call layer it asks for challenges and hands tickets to.
func (a *App) SetDoorCalls(c DoorCalls) {
	a.dr.mu.Lock()
	a.dr.calls = c
	first := c != nil && !a.dr.watching
	if first {
		a.dr.watching = true
	}
	a.dr.mu.Unlock()
	if g, ok := c.(memberGated); ok {
		g.SetMemberGate(a.callGate, a.callGone)
	}
	if first {
		// when a group's members or rights change, the coordinator's seats are read against the log again
		a.SubscribeChats(func(ch ConvChange) {
			if ch.Reload && ch.Ref.Kind == KindGroup {
				a.DoorSweep(ch.Ref.ID)
				a.callSweep(ch.Ref.ID)
			}
		})
	}
}

// DoorSweep removes the seats of the door calls of a group whose person is no longer a member that may
// speak in the room. Only the coordinator holds seats, so on any other node it finds none.
func (a *App) DoorSweep(group string) {
	a.dr.mu.Lock()
	calls := a.dr.calls
	a.dr.mu.Unlock()
	if calls == nil || a.cfg.Groups == nil || a.cfg.Convs == nil {
		return
	}
	type target struct{ id, room string }
	var ts []target
	now := a.nowT()
	a.gc.mu.Lock()
	for k := range a.gc.m {
		if g := a.gc.live(k, now); g != nil && g.door.on {
			if gr, room, _ := splitKey(k); gr == group {
				ts = append(ts, target{g.CallID, room})
			}
		}
	}
	a.gc.mu.Unlock()
	c := convlog.Group(group)
	for _, t := range ts {
		lg := doorLog{a: a, c: c, room: t.room}
		if !lg.HasLog() {
			continue
		}
		for _, n := range calls.DoorSeatNodes(t.id) {
			if !lg.Member(n) {
				calls.DoorNodeLeftGroup(t.id, n)
			}
		}
	}
}

// SetDoorDeviceNode gives the door the way from an authenticated call peer (a device) to its account.
func (a *App) SetDoorDeviceNode(f func(types.PeerID) ([32]byte, bool)) {
	a.dr.mu.Lock()
	a.dr.nodeOf = f
	a.dr.mu.Unlock()
}

// ---- announcements

// doorAnnouncementOK checks that an announcement with a door id commits to its starter: the id must
// recompute from the starter's node ID, the group, the room and the salt. The starter is the sender of a
// "call" and the member a keep-alive names in f. Anything that is not an announcement of a door call is fine.
func (a *App) doorAnnouncementOK(c convlog.Conv, w *callWire, fromHex string) bool {
	if w.K != "call" && w.K != "alive" {
		return true
	}
	if len(w.C) < len(door.IDPrefix) || w.C[:len(door.IDPrefix)] != door.IDPrefix {
		return w.DV == 0
	}
	starter := fromHex
	if w.K == "alive" {
		starter = w.F
		if starter != fromHex && !a.memberNode(c, starter) {
			return false
		}
	} else if w.F != fromHex {
		return false
	}
	sb, err1 := hex.DecodeString(starter)
	salt, err2 := hex.DecodeString(w.SL)
	if err1 != nil || err2 != nil || len(sb) != 32 || len(salt) != 16 {
		return false
	}
	var n door.Node
	var sl [16]byte
	copy(n[:], sb)
	copy(sl[:], salt)
	return door.CallID(n, w.G, w.R, sl) == w.C
}

func (a *App) doorOf(w *callWire, started string) doorCall {
	if len(w.C) < len(door.IDPrefix) || w.C[:len(door.IDPrefix)] != door.IDPrefix {
		return doorCall{}
	}
	return doorCall{on: true, salt: w.SL, starter: started}
}

// doorNoteAlive remembers a device that named itself as the coordinator in a keep-alive (§9.4.4a).
// Call with mu held.
func (a *App) doorNoteAlive(g *gcall, w *callWire, now time.Time) {
	if !g.door.on || w.K != "alive" || w.D == "" {
		return
	}
	raw, err := hex.DecodeString(w.D)
	if err != nil || len(raw) != 32 {
		return
	}
	var p door.Peer
	copy(p[:], raw)
	l := g.door.aliveD
	for i := range l {
		if l[i].Peer == p {
			l[i].At = now
			return
		}
	}
	if len(l) >= 64 { // one slot per device, newest kept
		sort.Slice(l, func(i, j int) bool { return l[i].At.After(l[j].At) })
		l = l[:63]
	}
	g.door.aliveD = append(l, door.Alive{Peer: p, At: now})
}

// StartDoorRoomCall starts the call of a voice room with a door, or returns the one going on. Its id
// commits to this node (§9.4.3); nobody else can announce a call under it.
func (a *App) StartDoorRoomCall(ctx context.Context, group, room string) (GroupCallInfo, error) {
	if room == "" || len(group) > 64 || len(room) > 64 {
		return GroupCallInfo{}, ErrBadGroup
	}
	cv, c, err := a.callEnv(group, room)
	if err != nil {
		return GroupCallInfo{}, err
	}
	now := a.nowT()
	key := callKey(group, room)
	a.gc.mu.Lock()
	if g := a.gc.live(key, now); g != nil {
		out := g.snapshot()
		a.gc.mu.Unlock()
		return out, nil
	}
	var salt [16]byte
	if _, err := rand.Read(salt[:]); err != nil {
		a.gc.mu.Unlock()
		return GroupCallInfo{}, err
	}
	self := a.selfNodeHex()
	id := door.CallID(a.cfg.Self, group, room, salt)
	if id == "" {
		a.gc.mu.Unlock()
		return GroupCallInfo{}, ErrBadGroup
	}
	owner := cv.Log().Self().String()
	media := a.callPeer().String()
	g := &gcall{GroupCallInfo: GroupCallInfo{Room: room, CallID: id, Coordinator: media, From: self, StartedAt: now.Unix(), LastSeen: now.Unix()},
		owner: owner, in: map[string]int64{self: now.Unix()}, aliveSent: now,
		door: doorCall{on: true, salt: hex.EncodeToString(salt[:]), starter: self}}
	if !a.gc.put(key, g, now) {
		a.gc.mu.Unlock()
		return GroupCallInfo{}, ErrTooManyTransfers
	}
	out := g.snapshot()
	sl := g.door.salt
	a.gc.mu.Unlock()
	a.callSend(ctx, a.others(c), callWire{V: 1, K: "call", G: group, R: room, C: id, O: owner, D: media, F: self, DV: 1, SL: sl})
	return out, nil
}

// ---- the coordinator's environment

type doorEnv struct{ a *App }

// DoorEnv is what the call layer asks about calls with a door (call.DoorEnv).
func (a *App) DoorEnv() call.DoorEnv { return doorEnv{a} }

type doorLog struct {
	a    *App
	c    convlog.Conv
	room string
}

func (a *App) peerOfNode(c convlog.Conv, n [32]byte) (types.PeerID, bool) {
	if a.cfg.Groups == nil {
		return types.PeerID{}, false
	}
	for _, pub := range a.cfg.Groups.Members(c) {
		if convsync.NodeOf(pub) == n {
			return types.PeerPubKeyToID(types.PeerPublicKey(pub)), true
		}
	}
	return types.PeerID{}, false
}

func (l doorLog) HasLog() bool {
	if l.a.cfg.Convs == nil {
		return false
	}
	lg := l.a.cfg.Convs.Log()
	return lg.Open(l.c) == nil && lg.Participant(l.c, lg.Self())
}

func (l doorLog) rights(n door.Node) (convlog.Rights, bool) {
	p, ok := l.a.peerOfNode(l.c, n)
	if !ok {
		return convlog.Rights{}, false
	}
	lg := l.a.cfg.Convs.Log()
	if !lg.Participant(l.c, p) {
		return convlog.Rights{}, false
	}
	return lg.RightsIn(l.c, p, l.room), true
}

func (l doorLog) Member(n door.Node) bool {
	r, ok := l.rights(n)
	return ok && r.Voice
}

func (l doorLog) Moderator(n door.Node) bool {
	r, ok := l.rights(n)
	return ok && r.Manage
}

// callByID finds a live call with a door by its id. Call with mu held.
func (a *App) callByIDLocked(id string, now time.Time) (key string, g *gcall) {
	for k := range a.gc.m {
		if x := a.gc.live(k, now); x != nil && x.CallID == id && x.door.on {
			return k, x
		}
	}
	return "", nil
}

func (e doorEnv) Door(id string) (door.Config, bool) {
	a := e.a
	a.gc.mu.Lock()
	key, g := a.callByIDLocked(id, a.nowT())
	var starter, saltHex string
	if g != nil {
		starter, saltHex = g.door.starter, g.door.salt
	}
	a.gc.mu.Unlock()
	if g == nil || a.cfg.Groups == nil {
		return door.Config{}, false
	}
	group, room, _ := splitKey(key)
	sb, err := hex.DecodeString(starter)
	if err != nil || len(sb) != 32 {
		return door.Config{}, false
	}
	var st door.Node
	copy(st[:], sb)
	var salt [16]byte
	if raw, err := hex.DecodeString(saltHex); err == nil && len(raw) == 16 {
		copy(salt[:], raw)
	}
	return door.Config{CallID: id, Group: group, Room: room, Starter: st, Salt: salt, Log: doorLog{a: a, c: convlog.Group(group), room: room}}, true
}

func splitKey(key string) (group, room string, ok bool) {
	for i := 0; i < len(key); i++ {
		if key[i] == 0 {
			return key[:i], key[i+1:], true
		}
	}
	return key, "", false
}

func (e doorEnv) NodeOf(p types.PeerID) ([32]byte, bool) {
	e.a.dr.mu.Lock()
	f := e.a.dr.nodeOf
	e.a.dr.mu.Unlock()
	if f == nil {
		return [32]byte{}, false
	}
	return f(p)
}

// OnChallenge: the coordinator issued this knocker a challenge; the knock goes to the openers with it.
func (e doorEnv) OnChallenge(callID string, issuer types.PeerID, ch [16]byte) {
	e.a.collectChallenge(callID, issuer, ch)
}

// ---- the knocker

// DoorKnock starts the knock of this node at the call with this id: it asks the coordinator candidates for
// a challenge, and the knock goes to the openers with it. The call layer has already created the room
// (Calls.Join) and holds the join until a ticket comes. Without a seat after 30 s the screen is told
// "closed" (§9.4.8): nobody opened.
func (a *App) DoorKnock(ctx context.Context, callID string) error {
	now := a.nowT()
	a.gc.mu.Lock()
	key, g := a.callByIDLocked(callID, now)
	var dc doorCall
	var coord string
	if g != nil {
		dc = g.door
		coord = g.Coordinator
		dc.aliveD = append([]door.Alive(nil), g.door.aliveD...)
	}
	a.gc.mu.Unlock()
	if g == nil {
		return ErrNoDoor
	}
	group, room, _ := splitKey(key)
	a.dr.mu.Lock()
	if a.dr.mine == nil {
		a.dr.mine = map[string]*myKnock{}
	}
	if len(a.dr.mine) >= 16 {
		a.dr.mu.Unlock()
		return ErrNoDoor
	}
	a.dr.mine[callID] = &myKnock{group: group, room: room, at: now}
	wait := a.dr.wait()
	a.dr.mu.Unlock()

	var starterD *door.Peer
	if raw, err := hex.DecodeString(coord); err == nil && len(raw) == 32 {
		var p door.Peer
		copy(p[:], raw)
		starterD = &p
	}
	rounds := door.Candidates(starterD, nil, dc.aliveD, now)
	a.askRounds(callID, rounds, 0)
	a.dr.later(wait, func() { a.knockTimedOut(callID) })
	return nil
}

func (a *App) askRounds(callID string, rounds [][]door.Peer, i int) {
	if i >= len(rounds) {
		return
	}
	a.dr.mu.Lock()
	m := a.dr.mine[callID]
	calls := a.dr.calls
	done := m == nil || m.sent
	a.dr.mu.Unlock()
	if done || calls == nil {
		return
	}
	to := make([]types.PeerID, 0, len(rounds[i]))
	for _, p := range rounds[i] {
		to = append(to, types.PeerID(p))
	}
	_ = calls.DoorAsk(callID, to)
	a.dr.later(askRound, func() { a.askRounds(callID, rounds, i+1) })
}

// openersOf lists whom a knock goes to: the starter first, then the moderators of the group by this node's
// copy of the log, at most 8 in all, in an order that depends on the knocker so that no moderator is always
// the one asked.
func (a *App) openersOf(group, room, starter string) [][32]byte {
	var out [][32]byte
	if sb, err := hex.DecodeString(starter); err == nil && len(sb) == 32 {
		var n [32]byte
		copy(n[:], sb)
		if n != a.cfg.Self {
			out = append(out, n)
		}
	}
	if a.cfg.Groups == nil || a.cfg.Convs == nil {
		return out
	}
	c := convlog.Group(group)
	l := a.cfg.Convs.Log()
	var mods [][32]byte
	for _, pub := range a.cfg.Groups.Members(c) {
		n := convsync.NodeOf(pub)
		if n == a.cfg.Self || hex.EncodeToString(n[:]) == starter {
			continue
		}
		if l.RightsIn(c, types.PeerPubKeyToID(types.PeerPublicKey(pub)), room).Manage {
			mods = append(mods, n)
		}
	}
	sort.Slice(mods, func(i, j int) bool {
		for k := range mods[i] {
			x, y := mods[i][k]^a.cfg.Self[k], mods[j][k]^a.cfg.Self[k]
			if x != y {
				return x < y
			}
		}
		return false
	})
	for _, n := range mods {
		if len(out) >= maxOpeners {
			break
		}
		out = append(out, n)
	}
	return out
}

// collectChallenge keeps a challenge a knocker got from an asked device. The first one starts a window of 3 s;
// the knock carries every challenge that came in it, up to four, because an asked device that is not the
// coordinator may answer too (with a challenge of its own invention) and the knocker cannot tell which is which.
func (a *App) collectChallenge(callID string, issuer types.PeerID, ch [16]byte) {
	a.dr.mu.Lock()
	m := a.dr.mine[callID]
	if m == nil || m.sent || len(m.offers) >= door.MaxOffers {
		a.dr.mu.Unlock()
		return
	}
	for _, o := range m.offers {
		if o.Issuer == door.Peer(issuer) {
			a.dr.mu.Unlock()
			return // one challenge per asked device
		}
	}
	m.offers = append(m.offers, door.Offer{Issuer: door.Peer(issuer), Ch: ch})
	first, full := len(m.offers) == 1, len(m.offers) == door.MaxOffers
	win := a.dr.window()
	a.dr.mu.Unlock()
	if full {
		a.sendKnock(callID)
	} else if first {
		a.dr.later(win, func() { a.sendKnock(callID) })
	}
}

func (a *App) sendKnock(callID string) {
	a.dr.mu.Lock()
	m := a.dr.mine[callID]
	if m == nil || m.sent || len(m.offers) == 0 {
		a.dr.mu.Unlock()
		return
	}
	m.sent = true
	offers := append([]door.Offer(nil), m.offers...)
	group, room := m.group, m.room
	a.dr.mu.Unlock()
	a.gc.mu.Lock()
	_, g := a.callByIDLocked(callID, a.nowT())
	starter := ""
	if g != nil {
		starter = g.door.starter
	}
	a.gc.mu.Unlock()
	if g == nil {
		return
	}
	a.callSend(context.Background(), a.openersOf(group, room, starter), callWire{V: 1, K: "knock", G: group, R: room, C: callID,
		KP: hex.EncodeToString(a.callPeerBytes()), CH: door.EncodeOffers(offers)})
	a.emitGroup(GroupEvent{Kind: "calldoor", Group: group, Room: room, CallID: callID, Phase: "waiting"})
}

func (a *App) callPeerBytes() []byte { p := a.callPeer(); return p[:] }

func (a *App) knockTimedOut(callID string) {
	a.dr.mu.Lock()
	m := a.dr.mine[callID]
	delete(a.dr.mine, callID)
	a.dr.mu.Unlock()
	if m != nil {
		a.emitGroup(GroupEvent{Kind: "calldoor", Group: m.group, Room: m.room, CallID: callID, Phase: "closed"})
	}
}

// DoorKnockCancel takes the knock back: the openers drop it, nothing else changes.
func (a *App) DoorKnockCancel(ctx context.Context, callID string) {
	a.dr.mu.Lock()
	m := a.dr.mine[callID]
	delete(a.dr.mine, callID)
	a.dr.mu.Unlock()
	if m == nil {
		return
	}
	a.gc.mu.Lock()
	_, g := a.callByIDLocked(callID, a.nowT())
	starter := ""
	if g != nil {
		starter = g.door.starter
	}
	a.gc.mu.Unlock()
	if g != nil {
		a.callSend(ctx, a.openersOf(m.group, m.room, starter), callWire{V: 1, K: "knockcancel", G: m.group, R: m.room, C: callID})
	}
}

// ---- the opener

// DoorKnockInfo is a knock waiting for an answer.
type DoorKnockInfo struct {
	From string // hex node ID of the knocker
	At   int64
}

// DoorWaiting lists the knocks waiting at this node for the call of a room, oldest first.
func (a *App) DoorWaiting(group, room string) []DoorKnockInfo {
	a.gc.mu.Lock()
	defer a.gc.mu.Unlock()
	g := a.gc.live(callKey(group, room), a.nowT())
	if g == nil || !g.door.on || g.door.knocks == nil {
		return nil
	}
	var out []DoorKnockInfo
	for _, k := range g.door.knocks.Waiting() {
		out = append(out, DoorKnockInfo{From: hex.EncodeToString(k.From[:]), At: k.At.Unix()})
	}
	return out
}

func (a *App) mayOpenLocked(g *gcall, l *convlog.Log, c convlog.Conv, room string) bool {
	return g.From == a.selfNodeHex() || l.RightsIn(c, l.Self(), room).Manage
}

// DoorAdmit answers a knock: it signs a ticket for the knocker's challenge and sends it to the knocker
// alone. Only the starter and a moderator may; the coordinator checks again.
func (a *App) DoorAdmit(ctx context.Context, group, room, knocker string) error {
	cv, c, err := a.callEnv(group, room)
	if err != nil {
		return err
	}
	kb, err := hex.DecodeString(knocker)
	if err != nil || len(kb) != 32 {
		return ErrBadGroup
	}
	var kn [32]byte
	copy(kn[:], kb)
	a.gc.mu.Lock()
	g := a.gc.live(callKey(group, room), a.nowT())
	if g == nil || !g.door.on || g.door.knocks == nil {
		a.gc.mu.Unlock()
		return ErrNoDoor
	}
	if !a.mayOpenLocked(g, cv.Log(), c, room) {
		a.gc.mu.Unlock()
		return ErrNotOpener
	}
	id := g.CallID
	a.gc.mu.Unlock()
	// the coordinator's seats are its call layer's; on a node that holds them, a full room is said out loud
	// instead of letting the knocker wait for a ticket that cannot seat it
	a.dr.mu.Lock()
	dc := a.dr.calls
	a.dr.mu.Unlock()
	if dc != nil && len(dc.DoorSeatNodes(id)) >= door.MaxSeats {
		return ErrDoorFull
	}
	a.gc.mu.Lock()
	var k door.Knock
	var ok bool
	if g2 := a.gc.live(callKey(group, room), a.nowT()); g2 != nil && g2.door.knocks != nil {
		k, ok = g2.door.knocks.Take(kn)
	}
	a.gc.mu.Unlock()
	if !ok {
		return ErrNoDoor
	}
	if a.cfg.DoorSign == nil {
		return ErrNoDoor
	}
	var key [33]byte
	key[0] = 1
	copy(key[1:], a.cfg.DoorPub[:])
	// One ticket per challenge in the knock: the knocker does not know which asked device is the coordinator, and an
	// opener that is in the call does (the call layer's own state): it signs only for that one. An opener outside
	// the call signs for all of them; a ticket for a challenge the coordinator did not issue is useless anyway.
	offers := k.Offers
	if len(offers) == 0 {
		offers = []door.Offer{{Ch: k.Ch}}
	}
	a.dr.mu.Lock()
	calls := a.dr.calls
	a.dr.mu.Unlock()
	if calls != nil {
		if co, ok := calls.DoorCoordinator(id); ok {
			var only []door.Offer
			for _, o := range offers {
				if o.Issuer == door.Peer(co) {
					only = append(only, o)
				}
			}
			if len(only) > 0 {
				offers = only
			}
		}
	}
	sent := 0
	for _, o := range offers {
		raw := door.Ticket{Ver: 1, CallID: id, Group: group, Room: room, Peer: k.Peer, Node: k.From, OpenerKey: key, Challenge: o.Ch}.SignWith(a.cfg.DoorSign)
		if raw == nil {
			continue
		}
		a.callSend(ctx, [][32]byte{k.From}, callWire{V: 1, K: "admit", G: group, R: room, C: id, TK: base64.RawURLEncoding.EncodeToString(raw)})
		sent++
	}
	if sent == 0 {
		return ErrNoDoor
	}
	return nil
}

// DoorDismiss drops a knock from the opener's screen. There is no "no": the knocker is told nothing.
func (a *App) DoorDismiss(group, room, knocker string) {
	kb, err := hex.DecodeString(knocker)
	if err != nil || len(kb) != 32 {
		return
	}
	var kn [32]byte
	copy(kn[:], kb)
	a.gc.mu.Lock()
	if g := a.gc.live(callKey(group, room), a.nowT()); g != nil && g.door.on && g.door.knocks != nil {
		g.door.knocks.Cancel(kn)
	}
	a.gc.mu.Unlock()
}

// onDoorKindLocked handles knock, knockcancel and admit (services.md 9.4.7); every refusal is silence.
// Call with mu held. The returned functions run after it is released.
func (a *App) onDoorKindLocked(w *callWire, from [32]byte, fromHex string, peer types.PeerID, l *convlog.Log, c convlog.Conv,
	g *gcall, now time.Time) ([]GroupEvent, []func()) {
	if g == nil || !g.door.on || g.CallID != w.C || from == a.cfg.Self {
		return nil, nil
	}
	switch w.K {
	case "knock":
		if !a.mayOpenLocked(g, l, c, w.R) {
			return nil, nil
		}
		kp, err1 := hex.DecodeString(w.KP)
		offers, okc := door.ParseOffers(w.CH)
		if err1 != nil || !okc || len(kp) != 32 {
			return nil, nil
		}
		a.dr.mu.Lock()
		lim := a.dr.limiter(a.nowT)
		a.dr.mu.Unlock()
		if g.door.knocks == nil {
			g.door.knocks = door.NewKnocks(a.nowT, lim)
		}
		var kpp door.Peer
		copy(kpp[:], kp)
		if !g.door.knocks.AcceptOffers(from, kpp, offers) {
			return nil, nil
		}
		return []GroupEvent{{Kind: "calldoor", Group: w.G, Room: w.R, CallID: w.C, From: fromHex, Phase: "knock"}}, nil
	case "knockcancel":
		if g.door.knocks == nil {
			return nil, nil
		}
		for _, k := range g.door.knocks.Waiting() {
			if k.From == from {
				g.door.knocks.Cancel(from)
				return []GroupEvent{{Kind: "calldoor", Group: w.G, Room: w.R, CallID: w.C, From: fromHex, Phase: "cancel"}}, nil
			}
		}
		return nil, nil
	case "admit":
		return a.onAdmitLocked(w, fromHex, peer, l, c, g)
	}
	return nil, nil
}

func (a *App) onAdmitLocked(w *callWire, fromHex string, peer types.PeerID, l *convlog.Log, c convlog.Conv, g *gcall) ([]GroupEvent, []func()) {
	// only the opener's own signed ticket for a knock of this node's is taken, from the starter or a moderator
	if fromHex != g.door.starter && !l.RightsIn(c, peer, w.R).Manage {
		return nil, nil
	}
	a.dr.mu.Lock()
	m := a.dr.mine[w.C]
	calls := a.dr.calls
	var offers []door.Offer
	if m != nil && m.sent {
		offers = append(offers, m.offers...)
	}
	a.dr.mu.Unlock()
	if m == nil || len(offers) == 0 || calls == nil {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(w.TK)
	if err != nil {
		return nil, nil
	}
	t, ok := door.ReadTicket(raw)
	if !ok || t.CallID != w.C || t.Group != w.G || t.Room != w.R || t.Node != a.cfg.Self || t.Peer != door.Peer(a.callPeer()) {
		return nil, nil
	}
	mine := false
	for _, o := range offers {
		mine = mine || o.Ch == t.Challenge
	}
	if !mine {
		return nil, nil // a ticket for a challenge this node did not put into its knock
	}
	id := w.C
	var evs []GroupEvent
	a.dr.mu.Lock()
	if m.sent && !m.admitted {
		m.admitted = true // the screen is told once, however many tickets come
		evs = []GroupEvent{{Kind: "calldoor", Group: w.G, Room: w.R, CallID: w.C, Phase: "admitted"}}
	}
	a.dr.mu.Unlock()
	return evs, []func(){func() { _ = calls.SetDoorTicket(id, raw) }}
}

// DoorAnnounceCoordinator sends a keep-alive that names this node as the coordinator of a call with a door,
// at once and outside the usual spacing: after a change of coordinator a knocker finds the new one from it.
func (a *App) DoorAnnounceCoordinator(ctx context.Context, callID, coordinator string) {
	now := a.nowT()
	a.gc.mu.Lock()
	key, g := a.callByIDLocked(callID, now)
	if g == nil {
		a.gc.mu.Unlock()
		return
	}
	g.Coordinator = coordinator
	g.aliveSent = now
	owner, from, sl := g.owner, g.From, g.door.salt
	a.gc.mu.Unlock()
	group, room, _ := splitKey(key)
	c := convlog.Group(group)
	a.callSend(ctx, a.others(c), callWire{V: 1, K: "alive", G: group, R: room, C: callID, O: owner, D: coordinator, F: from, DV: 1, SL: sl})
}
