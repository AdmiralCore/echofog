package app

// The join messages beyond what a node answers at once, and the first repeats of a newcomer. Nothing
// here is on the wire: a request that waits is the same fogjoin2 message, and so is a repeat.

import (
	"context"
	"encoding/hex"
	mrand "math/rand/v2"
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	"github.com/echofog/echofog-core/internal/v2/convsync"
)

const (
	// maxJoinWaiting and joinWaitFor bound the requests of one group that wait for their turn.
	maxJoinWaiting = 128
	joinWaitFor    = 10 * time.Minute
	// joinBeat is how often a running app serves the waiting requests and sends the early repeats.
	joinBeat = 5 * time.Second
)

// joinEarly are the times between the first repeats of a join message, each spread by ±30 %; after
// them it is repeated every joinRetry as before.
var joinEarly = [...]time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute}

// joinWait is a request that waits for the history of its group.
type joinWait struct {
	m   joinMsg
	pub [32]byte
	at  time.Time
}

// handedRec is when the history of a group went to a key last, and how many times it did so before that
// with less than handOverEvery between.
type handedRec struct {
	at    time.Time
	again int
}

// handedLocked says whether the history of group went to pub too lately to go again: less than
// handOverEvery ago. A key that is not in the group may have lost it on the way, so its first repeats
// (joinEarly) are answered, each no sooner than half of the time a newcomer leaves before it. a.hmu is
// held.
func (a *App) handedLocked(group string, pub [32]byte, member bool, now time.Time) bool {
	r, ok := a.handed[group+"/"+hex.EncodeToString(pub[:])]
	gap := handOverEvery
	if !member && r.again < len(joinEarly) {
		gap = joinEarly[r.again] / 2
	}
	return ok && now.Sub(r.at) < gap
}

// noteHandedLocked notes that the history goes to pub now; the table is bounded. a.hmu is held.
func (a *App) noteHandedLocked(group string, pub [32]byte, now time.Time) {
	if a.handed == nil || len(a.handed) >= maxHanded {
		for key, r := range a.handed {
			if now.Sub(r.at) >= handOverEvery {
				delete(a.handed, key)
			}
		}
		if a.handed == nil || len(a.handed) >= maxHanded {
			a.handed = map[string]handedRec{}
		}
	}
	key := group + "/" + hex.EncodeToString(pub[:])
	r, ok := a.handed[key]
	if ok && now.Sub(r.at) < handOverEvery {
		r.again++
	} else {
		r.again = 0
	}
	r.at = now
	a.handed[key] = r
}

// handOrQueue tells whether the history of a group may go to a key now: as often as handedLocked lets
// it, so that a repeated message costs little, and by the bucket of the whole group (takeHandOverLocked), so that new keys,
// which cost nothing to make, do not turn small messages into large answers. A request over that limit
// waits for its turn (serveJoinQueue), one place for each key.
func (a *App) handOrQueue(m joinMsg, pub [32]byte, member bool) bool {
	now := a.cfg.Clock.Now()
	a.hmu.Lock()
	defer a.hmu.Unlock()
	if a.handedLocked(m.Group, pub, member, now) {
		return false
	}
	a.expireJoinsLocked(m.Group, now)
	q := a.handQueue[m.Group]
	if i := slices.IndexFunc(q, func(w joinWait) bool { return w.pub == pub }); i >= 0 {
		q[i].m = m // the same newcomer, perhaps by another link: the place stays
		return false
	}
	if len(q) == 0 && a.takeHandOverLocked(m.Group, now) {
		a.noteHandedLocked(m.Group, pub, now)
		return true
	}
	if len(q) >= maxJoinWaiting {
		dlJoinDropped(m.Group, pub, "queue-full")
		return false
	}
	if a.handQueue == nil {
		a.handQueue = map[string][]joinWait{}
	}
	a.handQueue[m.Group] = append(q, joinWait{m: m, pub: pub, at: now})
	dlJoinQueued(m.Group, pub, len(q)+1)
	return false
}

// expireJoinsLocked drops the requests of a group that waited joinWaitFor. a.hmu is held.
func (a *App) expireJoinsLocked(group string, now time.Time) {
	q := a.handQueue[group]
	n := 0
	for n < len(q) && now.Sub(q[n].at) >= joinWaitFor {
		dlJoinDropped(group, q[n].pub, "expired")
		n++
	}
	switch {
	case n == len(q):
		delete(a.handQueue, group)
	case n > 0:
		a.handQueue[group] = slices.Delete(q, 0, n)
	}
}

// serveJoinQueue hands the history to the newcomers that wait for it, in the order they came, as far
// as the limit of each group allows now.
func (a *App) serveJoinQueue(ctx context.Context) {
	a.hmu.Lock()
	a.dropOldHistoriesLocked(a.cfg.Clock.Now())
	groups := make([]string, 0, len(a.handQueue))
	for g := range a.handQueue {
		groups = append(groups, g)
	}
	a.hmu.Unlock()
	for _, g := range groups {
		for ctx.Err() == nil && a.serveJoin(ctx, g) {
		}
	}
}

// serveJoin takes the first request that waits for group; false when none can be taken now.
func (a *App) serveJoin(ctx context.Context, group string) bool {
	a.hmu.Lock()
	a.expireJoinsLocked(group, a.cfg.Clock.Now())
	q := a.handQueue[group]
	if len(q) == 0 {
		a.hmu.Unlock()
		return false
	}
	w := q[0]
	a.hmu.Unlock()
	// things may have changed while it waited: it is weighed as a request that has just come
	cv, c, inv, ok := a.joinAllowed(w.m, w.pub)
	approval := ok && needsApproval(cv, c, inv, w.pub) // a member removed meanwhile
	member := ok && isMember(cv, c, w.pub)
	a.hmu.Lock()
	q = a.handQueue[group]
	if len(q) == 0 || q[0].pub != w.pub {
		a.hmu.Unlock()
		return true // another took it
	}
	now := a.cfg.Clock.Now()
	ok = ok && !approval && !a.handedLocked(group, w.pub, member, now)
	if ok && !a.takeHandOverLocked(group, now) {
		a.hmu.Unlock()
		return false
	}
	if ok {
		a.noteHandedLocked(group, w.pub, now)
	}
	if len(q) == 1 {
		delete(a.handQueue, group)
	} else {
		a.handQueue[group] = slices.Delete(q, 0, 1)
	}
	a.hmu.Unlock()
	switch {
	case approval:
		a.noteRequest(c, w.pub, inv) // no history, and no turn of the others taken
	case ok:
		a.handOver(ctx, cv, c, w.pub)
	}
	return true
}

// dlJoinQueued writes a line about a join request that is put to wait, with the length of the queue.
func dlJoinQueued(group string, pub [32]byte, waiting int) {
	c := convlog.Group(group)
	node := convsync.NodeOf(pub)
	chat.Journal(nil, "join request queued", "space", chat.ShortID(c.ID[:]), "from", chat.ShortID(node[:]), "waiting", waiting)
}

// dlJoinDropped writes a line about a join request that is not answered (chat/deliverylog.go).
func dlJoinDropped(group string, pub [32]byte, cause string) {
	c := convlog.Group(group)
	node := convsync.NodeOf(pub)
	chat.Journal(nil, "join request dropped", "space", chat.ShortID(c.ID[:]), "from", chat.ShortID(node[:]), "cause", cause)
}

// earlyAsk is the next of the first repeats of a join message.
type earlyAsk struct {
	n  int // the repeats made
	at time.Time
}

// spread is d ±30 %.
func spread(d time.Duration) time.Duration {
	return d*7/10 + time.Duration(mrand.Float64()*float64(d*6/10))
}

// planEarlyAsks starts the first repeats of the join message of a group that has just gone out.
func (a *App) planEarlyAsks(group string) {
	a.jr.mu.Lock()
	defer a.jr.mu.Unlock()
	if a.jr.early == nil {
		a.jr.early = map[string]earlyAsk{}
	}
	a.jr.early[group] = earlyAsk{at: a.cfg.Clock.Now().Add(spread(joinEarly[0]))}
}

// retryEarlyJoins sends the first repeats of the join messages that are due.
func (a *App) retryEarlyJoins(ctx context.Context) {
	b, cv, err := a.groupEnv()
	if err != nil {
		return
	}
	now := a.cfg.Clock.Now()
	var due []string
	a.jr.mu.Lock()
	for g, e := range a.jr.early {
		if !now.Before(e.at) {
			due = append(due, g)
		}
	}
	a.jr.mu.Unlock()
	for _, id := range due {
		if ctx.Err() != nil {
			return
		}
		r, ok := b.rec(id)
		c := convlog.Group(id)
		if !ok || r.pendingUntil() == 0 || r.waitOver(now) || r.Until > 0 && r.Until <= now.Unix() ||
			cv.Log().Open(c) != nil || cv.Log().Participant(c, cv.Log().Self()) {
			a.jr.mu.Lock()
			delete(a.jr.early, id)
			a.jr.mu.Unlock()
			continue
		}
		if !a.claimJoinAsk(id, now, joinAskMin*7/10) {
			continue // it has just gone out another way: the next beat
		}
		a.jr.mu.Lock()
		if e, ok := a.jr.early[id]; ok {
			if e.n++; e.n < len(joinEarly) {
				e.at = now.Add(spread(joinEarly[e.n]))
				a.jr.early[id] = e
			} else {
				delete(a.jr.early, id)
			}
		}
		a.jr.mu.Unlock()
		a.askToJoin(ctx, r)
	}
}
