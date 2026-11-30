package app

// Members of a space reach each other by what each of them published into the space's log
// (docs/protocol/v2/drafts/reach-card.md §7). This file publishes this node's record, rotates its
// group pass when somebody leaves, and tells the runtime the way to a member.

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/internal/v2/node"
)

const (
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
}

type spaceWay struct {
	space    string
	account  [32]byte // node ID
	secret   []byte
	notAfter uint64
}

type spaceState struct {
	pub sync.Mutex // one publication at a time: a record is written once

	mu   sync.Mutex
	ways map[[32]byte][]spaceWay // device: one per shared space

	kick chan struct{}
	stop context.CancelFunc
	done chan struct{}

	rot      sync.Mutex
	rotated  map[string]time.Time // space: the last rotation
	pending  map[string]bool      // spaces that wait for a rotation
	day      int64                // the day the budgets below count
	perSpace map[string]int
	inDay    int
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
			if pub == self || !members[pub] || r.NotAfter <= now {
				continue
			}
			account := convsync.NodeOf(pub)
			device, err := rt.LearnReachCard(r.Card, r.Secret, node.NodeID(account))
			if err != nil {
				continue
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
	spaces := a.joinedSpaces()
	a.indexWays(spaces)
	rt, ok := a.spaceRT()
	if !ok || !rt.ReachOnly() {
		return true
	}
	a.rotatePending(rt)
	self := a.cfg.Groups.cfg.Pub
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
	if cur, ok := l.Reaches(c)[self]; ok && bytes.Equal(cur.Secret, way.Secret) && cur.NotAfter == way.NotAfter {
		return true
	}
	raw, _, err := l.AppendReach(c, convlog.EncodeReachBody(way.Card, way.Secret, way.Relay[:], way.NotAfter))
	if err != nil {
		return true
	}
	_ = a.cfg.Convs.Publish(ctx, c, raw)
	return true
}

// spaceMemberGone is told that the log removed or banned a member of a space. Its sessions by the
// group pass end at once, and this node's secret of the space is replaced: the one who left holds
// the old one (it admits only members, so a rotation merged into a later one lets nobody in).
func (a *App) spaceMemberGone(group string, member [32]byte) {
	rt, ok := a.spaceRT()
	if !ok {
		return
	}
	if member == a.cfg.Groups.cfg.Pub {
		_ = rt.RotateGroupPass(group) // we left: nobody reaches us by the space any more
		return
	}
	rt.CloseSpaceSessions(group, node.NodeID(convsync.NodeOf(member)))
	a.spc.rot.Lock()
	if a.spc.pending == nil {
		a.spc.pending = map[string]bool{}
	}
	a.spc.pending[group] = true
	a.spc.rot.Unlock()
}

// rotatePending makes the rotations that wait, within the budgets.
func (a *App) rotatePending(rt spaceRuntime) {
	now := a.cfg.Clock.Now()
	a.spc.rot.Lock()
	defer a.spc.rot.Unlock()
	if day := now.Unix() / 86400; day != a.spc.day || a.spc.perSpace == nil {
		a.spc.day, a.spc.perSpace, a.spc.inDay = day, map[string]int{}, 0
	}
	if a.spc.rotated == nil {
		a.spc.rotated = map[string]time.Time{}
	}
	for group := range a.spc.pending {
		if last, ok := a.spc.rotated[group]; ok && now.Sub(last) < rotationMerge {
			continue
		}
		if a.spc.perSpace[group] >= rotationsPerDay || a.spc.inDay >= rotationsDayAll {
			continue
		}
		if rt.RotateGroupPass(group) != nil {
			continue
		}
		a.spc.rotated[group] = now
		a.spc.perSpace[group]++
		a.spc.inDay++
		delete(a.spc.pending, group)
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
	if rt, ok := a.spaceRT(); ok {
		rt.GreetContact(node.NodeID(account))
	}
	return rec.contact(id), nil
}

var _ node.SpaceWays = (*App)(nil)
