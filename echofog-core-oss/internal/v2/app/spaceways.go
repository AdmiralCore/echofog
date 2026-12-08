package app

// Members of a space reach each other by what each of them published into the space's log
// (docs/protocol/v2/drafts/reach-card.md §7). This file publishes this node's record, rotates its
// group pass when somebody leaves, and tells the runtime the way to a member.

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
)

const (
	// cardMargin is how long before the end of the card of an anchor a record is written again with a
	// newer one; cardAgain the least time between two such writings in one space.
	cardMargin = 48 * time.Hour
	cardAgain  = 6 * time.Hour
	// spaceTick is how often the records are looked at when nothing else asks.
	spaceTick = 30 * time.Second
	// spaceGap is the least time between two passes of the worker: a busy chat changes often.
	spaceGap = 500 * time.Millisecond
	// spaceRetry is the wait before the next pass while an entry node does not hold a way yet.
	spaceRetry = 3 * time.Second
	// rotationMerge: rotations of one space closer than this are merged into the later one; the
	// budgets bound the new secrets the entry node must hold (drafts/reach-card.md §5, §7.2, T13).
	rotationMerge   = 10 * time.Minute
	rotationsPerDay = 4
	rotationsDayAll = 16
	// publishTimeout bounds one publication.
	publishTimeout = 10 * time.Second
)

// spaceRuntime is the part of *node.Runtime behind the spaces; a runtime without it has no ways.
type spaceRuntime interface {
	ReachOnly() bool
	SetSpaceWays(w node.SpaceWays)
	OnSessionUp(f func(account node.NodeID))
	GroupWay(ctx context.Context, space string) (node.GroupWay, error)
	RotateGroupPass(space string) error
	CloseSpaceSessions(space string, account node.NodeID)
	LearnReachCard(envelope, secret []byte, account node.NodeID) (node.DeviceID, error)
	GreetContact(account node.NodeID)
	RetryChat(account *node.NodeID)
	HasEntry() bool
	ForgetNewcomer(account node.NodeID)
}

type spaceWay struct {
	space    string
	account  [32]byte // node ID
	secret   []byte
	notAfter uint64
}

type spaceState struct {
	pub sync.Mutex // one publication at a time: a record is written once
	// carded is when a record of a space was last written again for the cards in it; under pub
	carded map[string]time.Time

	mu   sync.Mutex
	ways map[[32]byte][]spaceWay // device: one per shared space

	kick chan struct{}
	stop context.CancelFunc
	done chan struct{}

	// rot guards what is kept about the spaces over restarts: the members last seen, the rotations
	// that wait and the budgets (spaceMemory).
	rot sync.Mutex

	learned map[string]node.DeviceID // a reach card already in the book: its device

	// admit is the admission pointer of this node by space, once it was looked at; nil: none
	admit map[string]*convlog.AdmitPointer
	// admitting: one look at the admission queues at a time; admits waits for the work on them
	admitting atomic.Bool
	admits    sync.WaitGroup
}

// spaceMemory is kept in the store of the app, so that a removal seen before a restart still
// rotates after it, and the budgets of the day hold (drafts/reach-card.md §5, T13).
type spaceMemory struct {
	Members []string `json:"m,omitempty"` // account keys (hex) of the members last seen, this node's too
	Pending bool     `json:"p,omitempty"`
	Rotated int64    `json:"r,omitempty"` // unix seconds of the last rotation
	Day     int64    `json:"d,omitempty"`
	Count   int      `json:"c,omitempty"` // rotations of the day
}

const (
	spaceMemoryPrefix = "sp/"
	spaceBudgetKey    = "spbudget"
)

type spaceBudget struct {
	Day   int64 `json:"d"`
	Count int   `json:"c"`
}

func (a *App) spaceMemoryOf(group string) (spaceMemory, bool) {
	var m spaceMemory
	v, err := a.cfg.Store.Get([]byte(spaceMemoryPrefix + group))
	if err != nil || json.Unmarshal(v, &m) != nil {
		return spaceMemory{}, false
	}
	return m, true
}

func (a *App) keepSpaceMemory(group string, m spaceMemory) {
	if v, err := json.Marshal(m); err == nil {
		_ = a.cfg.Store.Put([]byte(spaceMemoryPrefix+group), v)
	}
}

// checkSpaceMembers compares the members of a space by the log with those seen last, and acts on
// whoever is gone: a removal or ban may reach the log in a change that names nobody (the views are
// computed again), and a restart must not forget it.
func (a *App) checkSpaceMembers(group string) {
	if _, ok := a.spaceRT(); !ok || a.cfg.Groups == nil || a.cfg.Convs == nil {
		return
	}
	if _, ok := a.cfg.Groups.rec(group); !ok {
		return
	}
	l := a.cfg.Convs.Log()
	c := convlog.Group(group)
	if !l.HasRoster(c) {
		return
	}
	now := map[string]bool{}
	for _, m := range l.Members(c) {
		now[hex.EncodeToString(m.Pub[:])] = true
	}
	var gone [][32]byte
	a.spc.rot.Lock()
	mem, seen := a.spaceMemoryOf(group)
	self := hex.EncodeToString(a.cfg.Groups.cfg.Pub[:])
	for _, was := range mem.Members {
		if !now[was] {
			if pub, ok := keyOfHex(was); ok {
				gone = append(gone, pub)
				if was != self {
					mem.Pending = true
				}
			}
		}
	}
	if !seen || len(gone) > 0 || len(mem.Members) != len(now) {
		mem.Members = mem.Members[:0]
		for k := range now {
			mem.Members = append(mem.Members, k)
		}
		sort.Strings(mem.Members)
		a.keepSpaceMemory(group, mem)
	}
	a.spc.rot.Unlock()
	for _, pub := range gone {
		a.spaceMemberGone(group, pub)
	}
}

func (a *App) spaceRT() (spaceRuntime, bool) {
	rt, ok := a.cfg.Runtime.(spaceRuntime)
	return rt, ok
}

// attachSpaces gives the runtime the ways of the spaces; before Start.
func (a *App) attachSpaces() {
	a.spc.kick = make(chan struct{}, 1)
	rt, ok := a.spaceRT()
	if !ok || a.cfg.Groups == nil || a.cfg.Convs == nil {
		return
	}
	rt.SetSpaceWays(a)
	rt.OnSessionUp(a.onSessionUp)
}

func (a *App) startSpaces() {
	if _, ok := a.spaceRT(); !ok || a.cfg.Groups == nil || a.cfg.Convs == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a.spc.stop, a.spc.done = cancel, done
	go func() {
		defer close(done)
		t := time.NewTicker(spaceTick)
		defer t.Stop()
		for {
			var retry <-chan time.Time
			if !a.refreshSpaces(ctx) {
				retry = time.After(spaceRetry)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(spaceGap):
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			case <-a.spc.kick:
			case <-retry:
			}
		}
	}()
}

func (a *App) stopSpaces() {
	if a.spc.stop == nil {
		return
	}
	a.spc.stop()
	<-a.spc.done
	a.spc.admits.Wait()
	a.spc.stop, a.spc.done = nil, nil
}

func (a *App) kickSpaces() {
	select {
	case a.spc.kick <- struct{}{}:
	default:
	}
}

// onSessionUp compares the logs with a member of a shared space and looks at the records again: the
// session may be the one with the entry node.
func (a *App) onSessionUp(account node.NodeID) {
	if !a.running.Load() {
		return
	}
	if h, ok := a.cfg.Convs.(interface {
		PeerUp(context.Context, [32]byte)
	}); ok && a.cfg.PubOf != nil {
		ctx, cancel := context.WithTimeout(context.Background(), publishTimeout)
		defer cancel()
		if pub, err := a.cfg.PubOf(ctx, account); err == nil {
			h.PeerUp(ctx, pub)
		}
	}
	a.kickSpaces()
}

// joinedSpaces are the groups this node is a member of, by the log, that are not closed.
func (a *App) joinedSpaces() []convlog.Conv {
	l := a.cfg.Convs.Log()
	var out []convlog.Conv
	for _, id := range a.cfg.Groups.ids() {
		c := convlog.Group(id)
		if l.HasRoster(c) && l.Participant(c, l.Self()) && !l.Closed(c) {
			out = append(out, c)
		}
	}
	return out
}

// membersByNode are the members of a space by the log, by node ID.
func (a *App) membersByNode(c convlog.Conv) map[[32]byte][32]byte {
	out := map[[32]byte][32]byte{}
	for _, m := range a.cfg.Convs.Log().Members(c) {
		out[convsync.NodeOf(m.Pub)] = m.Pub
	}
	return out
}

// Member says whether the account is a current member of the space: of a log with a roster that
// this node is in too. It admits the sessions of a group pass (node.SpaceWays).
func (a *App) Member(space string, account [32]byte) bool {
	if a.cfg.Groups == nil || a.cfg.Convs == nil {
		return false
	}
	if _, ok := a.cfg.Groups.rec(space); !ok {
		return false
	}
	l := a.cfg.Convs.Log()
	c := convlog.Group(space)
	if !l.HasRoster(c) || !l.Participant(c, l.Self()) || l.Closed(c) {
		return false
	}
	_, ok := a.membersByNode(c)[account]
	return ok
}

// Way is the secret a member of a shared space published for its device (node.SpaceWays). A record
// of an account that is not a member any more is not used.
func (a *App) Way(device [32]byte) ([]byte, bool) {
	a.spc.mu.Lock()
	list := append([]spaceWay(nil), a.spc.ways[device]...)
	a.spc.mu.Unlock()
	now := uint64(a.cfg.Clock.Now().Unix())
	var best *spaceWay
	for i := range list {
		w := &list[i]
		if w.notAfter <= now || !a.Member(w.space, w.account) {
			continue
		}
		if best == nil || w.notAfter > best.notAfter {
			best = w
		}
	}
	if best == nil {
		return nil, false
	}
	return append([]byte(nil), best.secret...), true
}

// indexWays reads the records of the members of every space and learns their cards.
func (a *App) indexWays(spaces []convlog.Conv) {
	rt, ok := a.spaceRT()
	if !ok {
		return
	}
	l := a.cfg.Convs.Log()
	self := a.cfg.Groups.cfg.Pub
	now := uint64(a.cfg.Clock.Now().Unix())
	ways := map[[32]byte][]spaceWay{}
	for _, c := range spaces {
		members := map[[32]byte]bool{}
		for _, pub := range a.membersByNode(c) {
			members[pub] = true
		}
		for pub, r := range l.Reaches(c) {
			if pub == self || !members[pub] || r.NotAfter <= now || len(r.Card) == 0 { // mail alone: no way
				continue
			}
			account := convsync.NodeOf(pub)
			// a card verified before needs no second look: a busy chat passes here often
			key := string(account[:]) + string(r.Card) + string(r.Secret)
			a.spc.mu.Lock()
			device, known := a.spc.learned[key]
			a.spc.mu.Unlock()
			if !known {
				var err error
				if device, err = rt.LearnReachCard(r.Card, r.Secret, node.NodeID(account)); err != nil {
					continue
				}
				a.spc.mu.Lock()
				if a.spc.learned == nil || len(a.spc.learned) > 4096 {
					a.spc.learned = map[string]node.DeviceID{}
				}
				a.spc.learned[key] = device
				a.spc.mu.Unlock()
			}
			ways[device] = append(ways[device], spaceWay{space: c.Group, account: account,
				secret: append([]byte(nil), r.Secret...), notAfter: r.NotAfter})
		}
	}
	var fresh []node.NodeID
	a.spc.mu.Lock()
	for device, list := range ways {
		if _, known := a.spc.ways[device]; !known && len(list) > 0 {
			fresh = append(fresh, node.NodeID(list[0].account))
		}
	}
	a.spc.ways = ways
	a.spc.mu.Unlock()
	for _, account := range fresh {
		rt.RetryChat(&account) // what waits for a member goes as soon as the way to it is known
	}
}

// refreshSpaces is one pass of the worker: the ways of the others, then the rotations that wait,
// then this node's own records. It reports whether every record could be looked at.
func (a *App) refreshSpaces(ctx context.Context) bool {
	for _, id := range a.cfg.Groups.ids() {
		a.checkSpaceMembers(id)
	}
	a.dropEndedLinkWays(ctx)
	spaces := a.joinedSpaces()
	a.indexWays(spaces)
	rt, ok := a.spaceRT()
	if !ok {
		return true
	}
	self := a.cfg.Groups.cfg.Pub
	a.refreshAdmit(ctx, spaces, self)
	if !rt.ReachOnly() { // no way to publish: how letters reach this node is all there is
		for _, c := range spaces {
			a.publishMail(ctx, rt, c, self)
		}
		return true
	}
	a.rotatePending(rt)
	done := true
	for _, c := range spaces {
		if ctx.Err() != nil {
			return true
		}
		if !a.publishReach(ctx, rt, c, self) {
			done = false
			break // no entry node holds the ways yet: the others would wait for the same
		}
	}
	return done
}

// How long the way to this node may hold an event of ours back: before the first record of a space
// it is worth a registration at the entry node, afterwards only what is there already.
const (
	reachFirstNew  = 3 * time.Second
	reachFirstWait = 100 * time.Millisecond
)

// reachFirst sends this node's record before an event of ours when the log does not hold it yet: a
// member who gets the event and then loses sight of us can still reach us, and without our record
// the two might never meet again.
func (a *App) reachFirst(ctx context.Context, c convlog.Conv, raw []byte) {
	rt, ok := a.spaceRT()
	if !ok || c.Kind != convlog.KindGroup || !rt.ReachOnly() {
		return
	}
	if e, _, err := convlog.Decode(raw); err != nil || e.Kind == convlog.KindReach {
		return
	}
	self := a.cfg.Groups.cfg.Pub
	wait := reachFirstWait
	if _, have := a.cfg.Convs.Log().Reaches(c)[self]; !have && rt.HasEntry() {
		wait = reachFirstNew
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	a.publishReach(ctx, rt, c, self)
}

// publishReach writes this node's record into a space when what the log holds is not the way to it
// any more. False: no entry node holds the way yet.
func (a *App) publishReach(ctx context.Context, rt spaceRuntime, c convlog.Conv, self [32]byte) bool {
	ctx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()
	way, err := rt.GroupWay(ctx, c.Group)
	if err != nil {
		return false
	}
	l := a.cfg.Convs.Log()
	a.spc.pub.Lock()
	defer a.spc.pub.Unlock()
	if !l.Participant(c, l.Self()) {
		return true
	}
	ext, kem := spaceMailOf(rt, c.Group)
	ext.Admit = a.admitFor(c, self)
	a.recordDevices(ctx, c)
	a.publishMemberKeys(ctx, c, self, kem)
	body := reachBody(way, ext)
	if cur, ok := l.Reaches(c)[self]; ok && bytes.Equal(cur.Secret, way.Secret) && cur.NotAfter == way.NotAfter && a.keepRecord(c, cur, body) {
		return true
	}
	raw, _, err := l.AppendReach(c, body)
	if err != nil {
		return true
	}
	_ = a.cfg.Convs.Publish(ctx, c, raw)
	return true
}

// publishMail writes the record of a member without a way into a space, once all of its mail part
// is there and the log does not hold it.
func (a *App) publishMail(ctx context.Context, rt spaceRuntime, c convlog.Conv, self [32]byte) {
	ext, kem := spaceMailOf(rt, c.Group)
	if len(ext.Anchors) == 0 || ext.Queue == nil || len(ext.SealKey) != convlog.SealKeyLen {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()
	l := a.cfg.Convs.Log()
	a.spc.pub.Lock()
	defer a.spc.pub.Unlock()
	if !l.Participant(c, l.Self()) {
		return
	}
	a.recordDevices(ctx, c)
	a.publishMemberKeys(ctx, c, self, kem)
	ext.Admit = a.admitFor(c, self)
	body := convlog.EncodeReachBodyExt(nil, nil, nil, ext.Queue.NotAfter, ext)
	if cur, ok := l.Reaches(c)[self]; ok && len(cur.Card) == 0 && a.keepRecord(c, cur, body) {
		return
	}
	raw, _, err := l.AppendReach(c, body)
	if err != nil {
		return
	}
	_ = a.cfg.Convs.Publish(ctx, c, raw)
}

// spaceMailRuntime is the part of *node.Runtime behind the mail of the spaces.
type spaceMailRuntime interface {
	SpaceMail(space string) (anchors []objects.Anchor, queue *chatpb.QueueRef, sealKey, kem []byte)
	CloseSpaceQueue(space string) error
}

// spaceMailOf is the mail part of this node's record in a space, and the key that goes apart.
func spaceMailOf(rt spaceRuntime, group string) (convlog.ReachExt, []byte) {
	var ext convlog.ReachExt
	m, ok := rt.(spaceMailRuntime)
	if !ok {
		return ext, nil
	}
	anchors, q, sealKey, kem := m.SpaceMail(group)
	cards, _ := rt.(interface{ AnchorCard([32]byte) []byte })
	for _, an := range anchors {
		reach := &convlog.ReachAnchor{Node: bytes.Clone(an.Node[:]), Hs: bytes.Clone(an.HS[:])}
		if cards != nil && len(ext.Anchors) < convlog.MaxReachAnchors {
			if card := cards.AnchorCard(an.Node); len(card) <= convlog.MaxAnchorCard {
				reach.Card = card
			}
		}
		ext.Anchors = append(ext.Anchors, reach)
	}
	if q != nil {
		ext.Queue = &convlog.ReachQueue{Anchor: q.GetAnchor(), Queue: q.GetQueue(), NotAfter: q.GetNotAfter()}
	}
	ext.SealKey = sealKey
	return ext, kem
}

// reachBody is the record of a way with its mail part; one that does not fit the bounds of a record
// goes without the cards of the anchors, and else without the mail part.
func reachBody(way node.GroupWay, ext convlog.ReachExt) []byte {
	encode := func(ext convlog.ReachExt) []byte {
		return convlog.EncodeReachBodyExt(way.Card, way.Secret, way.Relay[:], way.NotAfter, ext)
	}
	if b := fitReach(ext, encode); b != nil {
		return b
	}
	return convlog.EncodeReachBody(way.Card, way.Secret, way.Relay[:], way.NotAfter)
}

// fitReach is the record encode makes of the mail part, without the cards of its anchors when only
// so it fits; nil when it does not.
func fitReach(ext convlog.ReachExt, encode func(convlog.ReachExt) []byte) []byte {
	if b := encode(ext); convlog.ReachBodyFits(b) {
		return b
	}
	bare := ext
	bare.Anchors = nil
	for _, an := range ext.Anchors {
		bare.Anchors = append(bare.Anchors, &convlog.ReachAnchor{Node: an.Node, Hs: an.Hs})
	}
	if b := encode(bare); convlog.ReachBodyFits(b) {
		return b
	}
	return nil
}

// sameMail says whether the record kept says what body does: the same mail part, and no card that
// body brings anew or in place of one close to its end.
func sameMail(cur convlog.Reach, body []byte, stale func(card []byte) bool) bool {
	return sameWays(cur, body) && !cardsDue(cur, body, stale)
}

// cardsDue says whether body, of the same anchors as cur, has a card cur lacks, or another one in
// place of a card of cur that is close to its end.
func cardsDue(cur convlog.Reach, body []byte, stale func(card []byte) bool) bool {
	var next convlog.ReachBody
	if proto.Unmarshal(body, &next) != nil {
		return false
	}
	for i, an := range next.Anchors {
		if i < len(cur.Anchors) && len(an.GetCard()) > 0 && !bytes.Equal(an.GetCard(), cur.Anchors[i].Card) &&
			(len(cur.Anchors[i].Card) == 0 || stale(cur.Anchors[i].Card)) {
			return true
		}
	}
	return false
}

// keepRecord says whether the record the log holds stays: it names the mail part that body does, and
// its cards are good enough, or it was written again for them less than cardAgain ago. a.spc.pub is
// held.
func (a *App) keepRecord(c convlog.Conv, cur convlog.Reach, body []byte) bool {
	if !sameWays(cur, body) {
		return false
	}
	if !cardsDue(cur, body, a.staleCard) {
		return true
	}
	now := a.cfg.Clock.Now()
	if t, ok := a.spc.carded[c.Group]; ok && now.Sub(t) < cardAgain {
		return true
	}
	if a.spc.carded == nil {
		a.spc.carded = map[string]time.Time{}
	}
	a.spc.carded[c.Group] = now
	chat.Journal(nil, "reach record written again", "space", chat.ShortID(c.ID[:]), "cause", "anchor-card")
	return false
}

// staleCard says whether a card kept in a record ends within cardMargin, or is no card at all.
func (a *App) staleCard(card []byte) bool {
	_, err := objects.VerifyCard(card, a.cfg.Clock.Now().Add(cardMargin))
	return err != nil
}

// sameWays says whether the record kept names the mail part that body does, the cards of the anchors
// aside.
func sameWays(cur convlog.Reach, body []byte) bool {
	var next convlog.ReachBody
	if proto.Unmarshal(body, &next) != nil || len(next.Anchors) != len(cur.Anchors) || !bytes.Equal(next.SealKey, cur.SealKey) {
		return false
	}
	for i, an := range next.Anchors {
		if !bytes.Equal(an.GetNode(), cur.Anchors[i].Node) || !bytes.Equal(an.GetHs(), cur.Anchors[i].HS) {
			return false
		}
	}
	if !sameAdmit(cur.Admit, next.Admit) {
		return false
	}
	q := next.SpaceQueue
	if q == nil || cur.Queue == nil {
		return q == nil && cur.Queue == nil
	}
	return bytes.Equal(q.Queue, cur.Queue.Queue) && bytes.Equal(q.Anchor, cur.Queue.Anchor) && q.NotAfter == cur.Queue.NotAfter
}

// publishMemberKeys writes the key of this member that does not fit its reach record, when the log
// of the space does not hold it.
func (a *App) publishMemberKeys(ctx context.Context, c convlog.Conv, self [32]byte, kem []byte) {
	l := a.cfg.Convs.Log()
	if len(kem) != convlog.MemberKEMLen || bytes.Equal(l.MemberKEMKeys(c)[self], kem) {
		return
	}
	raw, _, err := l.AppendMemberKeys(c, convlog.EncodeMemberKeysBody(kem))
	if err != nil {
		return
	}
	_ = a.cfg.Convs.Publish(ctx, c, raw)
}

// spaceMemberGone acts on an account that is no member of a space any more. Its sessions by the
// group pass end at once; this node's secret of the space is replaced by rotatePending: the one who
// left holds the old one (it admits only members, so a rotation merged into a later one lets nobody
// in). When we left, our own pass goes at once.
func (a *App) spaceMemberGone(group string, member [32]byte) {
	rt, ok := a.spaceRT()
	if !ok {
		return
	}
	if member == a.cfg.Groups.cfg.Pub {
		_ = rt.RotateGroupPass(group) // we left: nobody reaches us by the space any more
		if m, ok := rt.(spaceMailRuntime); ok {
			_ = m.CloseSpaceQueue(group)
		}
		a.spc.admits.Add(1)
		go func() { // it asks anchors: the pass does not wait
			defer a.spc.admits.Done()
			ctx, cancel := context.WithTimeout(context.Background(), publishTimeout)
			defer cancel()
			a.closeAdmit(ctx, group)
		}()
		return
	}
	account := node.NodeID(convsync.NodeOf(member))
	rt.CloseSpaceSessions(group, account)
	rt.ForgetNewcomer(account)
}

// rotatePending makes the rotations that wait, within the budgets.
func (a *App) rotatePending(rt spaceRuntime) {
	now := a.cfg.Clock.Now()
	day := now.Unix() / 86400
	a.spc.rot.Lock()
	defer a.spc.rot.Unlock()
	var all spaceBudget
	if v, err := a.cfg.Store.Get([]byte(spaceBudgetKey)); err == nil {
		_ = json.Unmarshal(v, &all)
	}
	if all.Day != day {
		all = spaceBudget{Day: day}
	}
	for _, group := range a.cfg.Groups.ids() {
		mem, ok := a.spaceMemoryOf(group)
		if !ok || !mem.Pending {
			continue
		}
		if mem.Day != day {
			mem.Day, mem.Count = day, 0
		}
		if mem.Rotated != 0 && now.Sub(time.Unix(mem.Rotated, 0)) < rotationMerge ||
			mem.Count >= rotationsPerDay || all.Count >= rotationsDayAll {
			continue
		}
		if rt.RotateGroupPass(group) != nil {
			continue
		}
		mem.Pending, mem.Rotated = false, now.Unix()
		mem.Count++
		all.Count++
		a.keepSpaceMemory(group, mem)
		if v, err := json.Marshal(all); err == nil {
			_ = a.cfg.Store.Put([]byte(spaceBudgetKey), v)
		}
	}
}

// dropEndedLinkWays ends the ways of our links whose invitation is over: revoked by us or by
// another member, spent, expired, or of a space we are not in any more.
func (a *App) dropEndedLinkWays(ctx context.Context) {
	ents, err := a.cfg.Store.ScanFrom([]byte(linkCardPrefix), nil, store.MaxScanLimit)
	if err != nil {
		return
	}
	l := a.cfg.Convs.Log()
	now := a.cfg.Clock.Now().Unix()
	// an invitation being made keeps its way before the log knows it: not in between
	a.invites.mu.Lock()
	defer a.invites.mu.Unlock()
	for _, e := range ents {
		group, nonce, ok := strings.Cut(strings.TrimPrefix(string(e.Key), linkCardPrefix), "/")
		if !ok {
			continue
		}
		c := convlog.Group(group)
		_, kept := a.cfg.Groups.rec(group)
		if kept && l.HasRoster(c) && l.Participant(c, l.Self()) && !l.Closed(c) {
			if inv, known := l.InviteOf(c, nonce); known && !inv.Spent() && inv.Exp > now {
				continue
			}
		}
		a.dropInviteWay(ctx, group, nonce)
	}
}

// AddByKey adds a member of a shared space as a contact by its account key: the space already tells
// the way to it, so no link is needed (drafts/reach-card.md §7.2). ErrNoWay when no shared space
// does.
func (a *App) AddByKey(ctx context.Context, key string) (Contact, error) {
	raw, err := hex.DecodeString(strings.ToLower(strings.TrimSpace(key)))
	if err != nil || len(raw) != 32 || a.cfg.Groups == nil || a.cfg.Convs == nil {
		return Contact{}, ErrNoWay
	}
	pub := [32]byte(raw)
	if pub == a.cfg.Groups.cfg.Pub {
		return Contact{}, ErrSelf
	}
	account := convsync.NodeOf(pub)
	a.indexWays(a.joinedSpaces())
	now := uint64(a.cfg.Clock.Now().Unix())
	var device [32]byte
	var newest uint64
	a.spc.mu.Lock()
	for d, list := range a.spc.ways {
		for _, w := range list {
			if w.account == account && w.notAfter > now && w.notAfter > newest {
				device, newest = d, w.notAfter
			}
		}
	}
	a.spc.mu.Unlock()
	if newest == 0 {
		return Contact{}, ErrNoWay
	}
	id := hex.EncodeToString(account[:])
	a.cmu.Lock()
	rec, err := a.loadContact(id)
	switch {
	case errors.Is(err, ErrNoContact):
		if full, ferr := a.full(); ferr != nil || full {
			a.cmu.Unlock()
			if ferr != nil {
				return Contact{}, ferr
			}
			return Contact{}, ErrTooManyContacts
		}
		rec = contactRec{Alias: defaultAlias(id), Added: a.cfg.Clock.Now().Unix()}
	case err != nil:
		a.cmu.Unlock()
		return Contact{}, err
	case rec.Blocked:
		a.cmu.Unlock()
		return Contact{}, ErrBlocked
	}
	rec.Device = hex.EncodeToString(device[:])
	err = a.saveContact(id, rec)
	a.cmu.Unlock()
	if err != nil {
		return Contact{}, err
	}
	a.addedByHand(id)
	return rec.contact(id), nil
}

var _ node.SpaceWays = (*App)(nil)
