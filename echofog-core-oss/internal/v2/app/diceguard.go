package app

import (
	"context"
	"encoding/hex"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// The two facts the dice need from the node itself (dice.md sections 7.6 and 7.7): how long a member has been in a
// group by this node's own copy of the log, and whether this node was in trouble during a roll. The node supplies
// both without being asked: Config.MemberFresh and Config.Impaired replace them, and a test can.

// freshAge is how long a member counts as fresh: dice.md section 7.6.
const freshAge = 10 * time.Minute

// troubleEvery is how often the node looks at itself.
const troubleEvery = time.Second

// wallJump is how far the wall clock may move against the monotonic clock before the node counts itself as
// suspended (dice.md section 7.7).
const wallJump = 2 * time.Second

type diceGuard struct {
	mu     sync.Mutex
	known  map[string]bool                 // groups whose first change this process has seen (their members are old)
	joined map[string]map[string]time.Time // group -> node hex -> when this node saw the member join

	trouble time.Time // the last moment the node was in trouble; zero: never
	net     string
	peak    int // most live sessions lately
	peakAt  time.Time

	stop context.CancelFunc
}

// onChange follows the membership of a group. The first change of a group in this process is its history (every
// join in it is old); a join that comes later is seen as it happens, and that is the time it is counted from.
func (g *diceGuard) onChange(ch convlog.Change, now time.Time) {
	if ch.Conv.Kind != KindGroup {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.known == nil {
		g.known = map[string]bool{}
		g.joined = map[string]map[string]time.Time{}
	}
	if !g.known[ch.Conv.Group] {
		g.known[ch.Conv.Group] = true
		return
	}
	for _, m := range ch.Members {
		if m.Action != convlog.MemberJoin || len(m.Member) != 32 {
			continue
		}
		var pub [32]byte
		copy(pub[:], m.Member)
		g.note(ch.Conv.Group, nodeHexOfPub(pub), now)
	}
}

// note records a join. The caller holds g.mu.
func (g *diceGuard) note(group, node string, now time.Time) {
	if g.joined == nil {
		g.known = map[string]bool{}
		g.joined = map[string]map[string]time.Time{}
	}
	if g.joined[group] == nil {
		g.joined[group] = map[string]time.Time{}
	}
	if _, ok := g.joined[group][node]; !ok {
		g.joined[group][node] = now
	}
}

// joinedAt is when the member joined by this node's copy, and whether that is known at all.
func (g *diceGuard) joinedAt(group, node string) (time.Time, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	t, ok := g.joined[group][node]
	return t, ok
}

// sample is one look at the node: a wall clock that jumped, another network, a third of the sessions gone.
func (g *diceGuard) sample(now time.Time, jumped bool, net string, live int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if jumped || (g.net != "" && net != g.net) {
		g.trouble = now
	}
	g.net = net
	if live >= g.peak || now.Sub(g.peakAt) > time.Minute {
		g.peak, g.peakAt = live, now
	}
	// more than a third of all the sessions of the node ended (not only the ones to this call: the people who
	// would make a coalition leave together, and that must not hide their own failure)
	if g.peak >= 3 && live*3 < g.peak*2 {
		g.trouble = now
		g.peak, g.peakAt = live, now
	}
}

func (g *diceGuard) impairedSince(t time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return !g.trouble.IsZero() && !g.trouble.Before(t)
}

// memberFresh is MemberFresh of the node: the member joined less than ten minutes ago, in a group that was more than ten
// minutes old when they joined, by this node's own copy of the log. Whoever was in the group when this node first saw
// it is not fresh; this node itself is fresh for ten minutes after it joined a group that was old then.
func (a *App) memberFresh(group string, node [32]byte) bool {
	if f := a.cfg.Groups; f == nil {
		return false
	}
	_, _, _, rec, err := a.grp(group)
	if err != nil || rec.Genesis == nil {
		return false
	}
	now := a.nowT()
	var at time.Time
	if node == a.cfg.Self {
		at = time.UnixMilli(rec.Joined)
	} else {
		t, ok := a.dg.joinedAt(group, hex.EncodeToString(node[:]))
		if !ok {
			return false
		}
		at = t
	}
	if now.Sub(at) >= freshAge {
		return false
	}
	// a new group: everybody is a founder, and a group of a minute old can throw dice
	return at.Sub(time.UnixMilli(rec.Genesis.CreatedAt)) > freshAge
}

// startTroubleWatch looks at the node every second until stop. It reads the wall clock against the monotonic one
// (a sleep stops the monotonic clock on some systems and moves the wall one on all), the kind of network and the
// number of live sessions.
func (a *App) startTroubleWatch() {
	ctx, cancel := context.WithCancel(context.Background())
	a.dg.mu.Lock()
	if a.dg.stop != nil {
		a.dg.stop()
	}
	a.dg.stop = cancel
	a.dg.mu.Unlock()
	go func() {
		tk := time.NewTicker(troubleEvery)
		defer tk.Stop()
		prev := time.Now()
		for ticks := 0; ; ticks++ {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
			}
			cur := time.Now()
			jump := cur.Round(0).Sub(prev.Round(0)) - cur.Sub(prev)
			if jump < 0 {
				jump = -jump
			}
			// a tick that came much later than it should is a sleep too
			late := cur.Sub(prev) > troubleEvery+wallJump
			prev = cur
			net, live := "", 0
			if rt := a.cfg.Runtime; rt != nil {
				net = string(rt.NetClass())
				live = len(rt.Status().Sessions)
			}
			a.dg.sample(a.nowT(), jump > wallJump || late, net, live)
			if ticks%5 == 0 {
				a.checkDisk()
			}
		}
	}()
}

func (a *App) stopTroubleWatch() {
	a.dg.mu.Lock()
	stop := a.dg.stop
	a.dg.stop = nil
	a.dg.mu.Unlock()
	if stop != nil {
		stop()
	}
}
