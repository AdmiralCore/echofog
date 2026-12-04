package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
)

// Voice rooms (call-events.md §2.3, §2.4). Who enters a channel asks the members first and joins the live
// room that answers; a live room is announced again and again with its age; of two rooms of one channel one
// gives way. The announcements of rooms go into the queues of the members for the space, and only what came
// that way decides about merging.

const (
	// roomEnterWait is how long who enters a channel waits for a live room to answer.
	roomEnterWait = 1500 * time.Millisecond
	// roomBeaconEvery is how often a live room is announced; roomBeaconQuiet is how long the others in it leave
	// that to whoever started it, or to one another.
	roomBeaconEvery = 20 * time.Second
	roomBeaconQuiet = 25 * time.Second
	// roomSilent is when a live room that this node is not in counts as gone: three beacons missed.
	roomSilent = time.Minute
	// roomPresent is how long this node announces a room since the UI last said it is in it.
	roomPresent = 2 * callAliveEvery
	// roomAnswerEvery spaces the answers of one room to those who enter.
	roomAnswerEvery = 2 * time.Second
	// roomStale is the age of a stored letter above which its announcement leads nowhere.
	roomStale = time.Minute
	// roomSameAge and roomOld are the two measures of the table of merging, in seconds.
	roomSameAge = 10
	roomOld     = 120
	// roomAgeSlack is how much faster than our clock the age of a room we have heard of may grow, in seconds.
	roomAgeSlack = 30
	// roomKept is how long nonces and the first words of rooms are remembered.
	roomKept      = 10 * time.Minute
	roomSeenFor   = time.Hour
	maxRoomNonces = 4096
	maxRoomsSeen  = 1024
	roomNonce     = 8
)

// roomStored is when the anchor stored the letter an announcement came in.
var roomStored = chat.LetterStored

// roomMail writes into the queue of a member for a space; *convsync.Engine does.
type roomMail interface {
	SendRoom(c convlog.Conv, node [32]byte, pm *chatpb.PersonalMessageProto, unsent func()) bool
}

type memberLetterKey struct{}

// letterOf is the key of the account whose letter to this node as a member is being taken with ctx.
func letterOf(ctx context.Context) ([32]byte, bool) {
	pub, ok := ctx.Value(memberLetterKey{}).([32]byte)
	return pub, ok
}

type firstWord struct {
	age uint32
	at  time.Time
}

// roomBook is what this node remembers of rooms beside the calls. Call its methods with gc.mu held.
type roomBook struct {
	nonces   map[string]time.Time // call ID and nonce -> when it came
	first    map[string]firstWord // channel key and call ID -> the first age heard
	left     map[string]time.Time // channel key and call ID -> when this node moved out of it
	told     map[string]time.Time // channel key and call ID -> when the other room was told of
	answered map[string]time.Time // channel key -> when an enter was last answered
	waiting  map[string][]chan struct{}
	timer    *time.Timer
}

func (r *roomBook) stop() {
	if r.timer != nil {
		r.timer.Stop()
	}
	*r = roomBook{waiting: r.waiting}
}

// note keeps k in a bounded map of times; what is older than keep goes first, then anything.
func note(m *map[string]time.Time, k string, now time.Time, keep time.Duration, max int) {
	if *m == nil {
		*m = map[string]time.Time{}
	}
	if _, ok := (*m)[k]; !ok && len(*m) >= max {
		for old, at := range *m {
			if now.Sub(at) > keep {
				delete(*m, old)
			}
		}
		for old := range *m {
			if len(*m) < max {
				break
			}
			delete(*m, old)
		}
	}
	(*m)[k] = now
}

// replayed says whether this announcement came before, and remembers it.
func (r *roomBook) replayed(callID, nonce string, now time.Time) bool {
	k := callID + "\x00" + nonce
	if at, ok := r.nonces[k]; ok && now.Sub(at) <= roomKept {
		return true
	}
	note(&r.nonces, k, now, roomKept, maxRoomNonces)
	return false
}

// credible says whether a room may be as old as it is said to be: a room we have heard of ages no faster
// than our clock goes. The first word of a room is believed.
func (r *roomBook) credible(k string, age uint32, now time.Time) bool {
	f, ok := r.first[k]
	if ok && now.Sub(f.at) <= roomSeenFor {
		return int64(age) <= int64(f.age)+int64(now.Sub(f.at)/time.Second)+roomAgeSlack
	}
	if r.first == nil || len(r.first) >= maxRoomsSeen {
		r.first = map[string]firstWord{}
	}
	r.first[k] = firstWord{age: age, at: now}
	return true
}

type verdict int

const (
	keepRoom verdict = iota
	moveRoom         // ours gives way to theirs
	twoRooms         // both are old: a person decides
)

// mergeRooms is the table of two rooms of one channel, seen from the room mine.
func mergeRooms(mineAge int64, theirAge uint32, mine, theirs string) verdict {
	their := int64(theirAge)
	if mineAge > roomOld && their > roomOld {
		return twoRooms
	}
	if d := mineAge - their; d > roomSameAge {
		return keepRoom
	} else if d < -roomSameAge {
		return moveRoom
	}
	x, y := sha256.Sum256([]byte(mine)), sha256.Sum256([]byte(theirs))
	if bytes.Compare(x[:], y[:]) > 0 {
		return moveRoom
	}
	return keepRoom
}

// roomAge is the age of a room by the count of this node.
func (g *gcall) roomAge(now time.Time) uint32 {
	s := int64(now.Sub(g.born) / time.Second)
	return uint32(min(max(s, 0), maxRoomAge))
}

// silent says whether a live room that self is not in has not been heard of for too long.
func (g *gcall) silent(self string, now time.Time) bool {
	_, in := g.in[self]
	return !g.born.IsZero() && !in && now.Sub(time.Unix(g.LastSeen, 0)) > roomSilent
}

// shortCall names a call in the journal: the ID of a call makes the key of its media, so only a hash goes there.
func shortCall(id string) string {
	h := sha256.Sum256([]byte(id))
	return hex.EncodeToString(h[:4])
}

func roomLog(what, why, group, callID string) {
	slog.Info("voice room", "what", what, "why", why, "group", group[:min(len(group), 8)], "call", shortCall(callID))
}

func newRoomNonce() string {
	var b [roomNonce]byte
	_, _ = rand.Read(b[:]) // crypto/rand does not fail
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func validRoomNonce(s string) bool {
	if s == "" {
		return true
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	return err == nil && len(b) == roomNonce
}

// liveMark adds what makes an announcement that of a live room. Call with gc.mu held.
func (g *gcall) liveMark(w *callWire, now time.Time) {
	if g.Room == "" || g.born.IsZero() {
		return
	}
	age := g.roomAge(now)
	w.AG, w.LV, w.NM, w.NC = &age, true, min(len(g.in), maxInCall), newRoomNonce()
}

// inLetters says whether an announcement goes into the queues of the members.
func (w *callWire) inLetters() bool {
	return w.R != "" && (w.K == "call" || w.K == "alive" || w.K == "enter")
}

// roomSend puts an announcement of a room into the queues of the members and returns those who have none.
func (a *App) roomSend(ctx context.Context, to [][32]byte, w callWire, pm *chatpb.PersonalMessageProto) [][32]byte {
	m, ok := a.cfg.Convs.(roomMail)
	if !ok || !w.inLetters() {
		return to
	}
	var rest [][32]byte
	for _, n := range to {
		n := n
		if !m.SendRoom(convlog.Group(w.G), n, pm, func() {
			_, _ = a.cfg.Chat.Send(context.WithoutCancel(ctx), n, pm)
		}) {
			rest = append(rest, n)
		}
	}
	return rest
}

// roomWait registers a wait for a room of key. Call with mu held.
func (r *roomBook) wait(key string) chan struct{} {
	if r.waiting == nil {
		r.waiting = map[string][]chan struct{}{}
	}
	ch := make(chan struct{})
	r.waiting[key] = append(r.waiting[key], ch)
	return ch
}

// asked says whether somebody here waits for a room of key. Call with mu held.
func (r *roomBook) asked(key string) bool { return len(r.waiting[key]) > 0 }

// found wakes those who wait for a room of key. Call with mu held.
func (r *roomBook) found(key string) {
	for _, ch := range r.waiting[key] {
		close(ch)
	}
	delete(r.waiting, key)
}

// askRoom tells the members that this node enters a channel and waits a little for a live room.
func (a *App) askRoom(ctx context.Context, c convlog.Conv, group, room string) {
	to := a.others(c)
	if a.cfg.Chat == nil || len(to) == 0 {
		return
	}
	key := callKey(group, room)
	a.gc.mu.Lock()
	ch := a.gc.rooms.wait(key)
	a.gc.mu.Unlock()
	t := time.NewTimer(roomEnterWait)
	defer t.Stop()
	a.callSend(ctx, to, callWire{V: 1, K: "enter", G: group, R: room})
	select {
	case <-ch:
		return
	case <-t.C:
	case <-ctx.Done():
	}
	a.gc.mu.Lock()
	defer a.gc.mu.Unlock()
	a.gc.rooms.waiting[key] = slices.DeleteFunc(a.gc.rooms.waiting[key], func(x chan struct{}) bool { return x == ch })
}

// answerEnter says whether a room this node is in answers somebody who enters its channel now. Call with mu held.
func (a *App) answerEnter(g *gcall, key string, now time.Time) bool {
	if g == nil {
		return false
	}
	if _, in := g.in[a.selfNodeHex()]; !in {
		return false
	}
	if at, ok := a.gc.rooms.answered[key]; ok && now.Sub(at) < roomAnswerEvery && !now.Before(at) {
		return false
	}
	note(&a.gc.rooms.answered, key, now, roomAnswerEvery, maxGroupCalls)
	return true
}

// roomAnnounce tells the members of a live room this node is in.
func (a *App) roomAnnounce(ctx context.Context, group, room, callID string) {
	cv, c, err := a.callEnv(group, room)
	if err != nil {
		return
	}
	key := callKey(group, room)
	a.gc.mu.Lock()
	g := a.gc.live(key, a.nowT())
	if g == nil || g.CallID != callID {
		a.gc.mu.Unlock()
		return
	}
	wire, finish := a.aliveLocked(cv, c, g, key, group, room, g.Coordinator)
	a.gc.mu.Unlock()
	finish(&wire)
	a.callSend(ctx, a.others(c), wire)
}

// roomBeacons repeats the announcements of the live rooms this node is in: whoever started a room does, and
// the others when it has been quiet.
func (a *App) roomBeacons(ctx context.Context) {
	type room struct{ group, room, id string }
	var due []room
	self, now := a.selfNodeHex(), a.nowT()
	a.gc.mu.Lock()
	for key := range a.gc.m {
		g := a.gc.live(key, now)
		if g == nil || g.Room == "" || g.born.IsZero() {
			continue
		}
		at, in := g.in[self]
		if !in || now.Sub(time.Unix(at, 0)) > roomPresent || g.From != self && now.Sub(g.beaconHeard) <= roomBeaconQuiet {
			continue
		}
		group, r, ok := strings.Cut(key, "\x00")
		if ok {
			due = append(due, room{group, r, g.CallID})
		}
	}
	a.gc.mu.Unlock()
	for _, d := range due {
		a.roomAnnounce(ctx, d.group, d.room, d.id)
	}
}

// inARoom says whether this node is in a live room. Call with mu held.
func (a *App) inARoom() bool {
	self := a.selfNodeHex()
	for _, g := range a.gc.m {
		if _, in := g.in[self]; in && g.Room != "" && !g.born.IsZero() {
			return true
		}
	}
	return false
}

// armBeacons starts the repeating of announcements while this node is in a room.
func (a *App) armBeacons() {
	a.gc.mu.Lock()
	defer a.gc.mu.Unlock()
	a.armBeaconsLocked()
}

func (a *App) armBeaconsLocked() {
	if a.gc.rooms.timer != nil || !a.inARoom() {
		return
	}
	a.gc.rooms.timer = time.AfterFunc(roomBeaconEvery, func() {
		if a.running.Load() {
			a.roomBeacons(context.Background())
		}
		a.gc.mu.Lock()
		defer a.gc.mu.Unlock()
		a.gc.rooms.timer = nil
		a.armBeaconsLocked()
	})
}

// otherRoom decides about an announcement of a second room in a channel that has the room g. byLetter says it
// came in the letter of a member. It returns whether the announced room takes the place of g, and what is to be
// told and done. Call with mu held.
func (a *App) otherRoom(g *gcall, key string, w *callWire, from string, byLetter bool, now time.Time) (replace bool, evs []GroupEvent, post []func()) {
	if !byLetter || !w.LV {
		return false, nil, nil
	}
	r := &a.gc.rooms
	theirs := key + "\x00" + w.C
	if _, ok := r.left[theirs]; ok || !r.credible(theirs, *w.AG, now) {
		return false, nil, nil
	}
	self := a.selfNodeHex()
	_, in := g.in[self]
	why := "ours fell silent"
	if !g.silent(self, now) {
		switch mergeRooms(int64(g.roomAge(now)), *w.AG, g.CallID, w.C) {
		case keepRoom:
			return false, nil, nil
		case twoRooms:
			if at, ok := r.told[theirs]; in && (!ok || now.Sub(at) > roomKept) {
				note(&r.told, theirs, now, roomKept, maxRoomsSeen)
				evs = append(evs, GroupEvent{Kind: "callother", Group: w.G, From: from, CallID: w.C, Coordinator: w.D, Room: w.R, Count: w.NM})
			}
			return false, evs, nil
		}
		why = "the other is older or has the smaller hash"
	}
	if !a.gc.admit(a, w.G, key, from, now) {
		return false, nil, nil
	}
	note(&r.left, key+"\x00"+g.CallID, now, roomSeenFor, maxRoomsSeen)
	roomLog("moved", why, w.G, w.C)
	if in {
		old, group, room := g.CallID, w.G, w.R
		a.stageGoneLater(new([]string), g)
		post = append(post, func() {
			a.stageGone(old)
			if _, c, err := a.callEnv(group, room); err == nil {
				a.callSend(context.Background(), a.others(c), callWire{V: 1, K: "leave", G: group, R: room, C: old})
			}
		})
		if dr := a.gc.dice[key]; dr != nil {
			dr.stop()
			delete(a.gc.dice, key)
		}
		evs = append(evs, GroupEvent{Kind: "callmove", Group: w.G, From: from, CallID: w.C, Coordinator: w.D, Room: w.R})
	}
	return true, evs, post
}

// takeRoomLetter takes a call announcement that came in the letter of a member: only those of rooms are taken.
func (a *App) takeRoomLetter(ctx context.Context, pub [32]byte, pm *chatpb.PersonalMessageProto) {
	var w callWire
	md := pm.GetMetadata()
	if json.Unmarshal([]byte(md[len(callPrefix):]), &w) != nil || !w.inLetters() {
		return
	}
	a.OnGroupCall(context.WithValue(ctx, memberLetterKey{}, pub), convsync.NodeOf(pub), pm)
}
