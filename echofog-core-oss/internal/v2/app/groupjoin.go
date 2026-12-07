package app

// A newcomer's wait to be let into a group: until when the join message is repeated, and the repeats.
// Nothing here is on the wire: the repeat is the same fogjoin2 message (group-invite.md section 2).

import (
	"context"
	"encoding/hex"
	mrand "math/rand/v2"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
)

// joinAskMin is the least time between two join messages of one group, however they are asked for; the
// first of the early repeats may come 30 % sooner (joinqueue.go).
const joinAskMin = time.Minute

// nobodyAfter is how long every join message may stay undelivered before the wait says that nobody who
// may let us in is there.
const nobodyAfter = 8 * time.Second

type joinState struct {
	mu     sync.Mutex
	nobody map[string]bool      // group: the wait was last told as "nobody is there"
	asked  map[string]time.Time // group: when its join message went out last
	early  map[string]earlyAsk  // group: the next of its first repeats
	stop   context.CancelFunc
	done   chan struct{}
}

// pendingUntil is the time (unix seconds) up to which the join message of this record is repeated: a
// week after we asked, or the end of the link when that comes first. It is 0 for a group that does not
// wait for an admission: our own, and one we were let into once (a removed member does not ask again,
// or the link would bring them back by itself).
func (r groupRec) pendingUntil() int64 {
	if r.Via == "" || r.Added || r.Ended == "refused" {
		return 0
	}
	end := r.Joined/1000 + int64(requestTTL/time.Second)
	if r.Until > 0 && r.Until < end {
		end = r.Until
	}
	return end
}

// waitOver says whether a record's wait for an admission has passed its deadline.
func (r groupRec) waitOver(now time.Time) bool {
	end := r.pendingUntil()
	return end != 0 && end <= now.Unix()
}

// dropAt is the time (unix seconds) from which a group we are not in leaves the list by itself. A wait
// stays for requestTTL past its deadline, so that its end is seen; any other such record goes requestTTL
// after it was made. The person may remove either sooner (ForgetGroup).
func (r groupRec) dropAt() int64 {
	from := r.pendingUntil()
	if from == 0 {
		from = r.Joined / 1000
	}
	return from + int64(requestTTL/time.Second)
}

// nobodyThere says that none of the join messages of a waiting record has arrived, nobodyAfter or more
// after the link was taken. A message the outbox knows nothing of counts as arrived: we do not know.
func (a *App) nobodyThere(r groupRec) bool {
	now := a.cfg.Clock.Now()
	if r.pendingUntil() == 0 || r.waitOver(now) || now.Sub(time.UnixMilli(r.Joined)) < nobodyAfter {
		return false
	}
	out, ok := a.cfg.Chat.(chatOutbox)
	if !ok {
		return false
	}
	for _, h := range r.Asks {
		raw, err := hex.DecodeString(h)
		if err != nil || len(raw) != 16 {
			return false
		}
		if st, known := out.Status([16]byte(raw)); !known || st == chat.StateDelivered {
			return false
		}
	}
	return len(r.Asks) > 0
}

// tellNobody writes to the journal and tells the screen when a wait begins or stops being one that
// nobody can answer.
func (a *App) tellNobody() {
	b, cv, err := a.groupEnv()
	if err != nil {
		return
	}
	for _, id := range b.ids() {
		r, ok := b.rec(id)
		c := convlog.Group(id)
		is := ok && a.nobodyThere(r) && cv.Log().Open(c) == nil && !cv.Log().Participant(c, cv.Log().Self())
		a.jr.mu.Lock()
		was := a.jr.nobody[id]
		if a.jr.nobody == nil {
			a.jr.nobody = map[string]bool{}
		}
		a.jr.nobody[id] = is
		a.jr.mu.Unlock()
		if is == was {
			continue
		}
		if is {
			chat.Journal(nil, "join waits: nobody who may let in is there", "space", chat.ShortID(c.ID[:]), "asked", len(r.Asks))
		}
		a.emitGroup(GroupEvent{Kind: "requests", Group: id}) // no From: the list is read again, nothing rings
	}
}

// joinDelay is the time to the next repeat for a random r in [0, 1]: joinRetry ±20 % (AD13).
func joinDelay(r float64) time.Duration {
	return joinRetry*4/5 + time.Duration(r*float64(joinRetry*2/5))
}

// noteJoinAsked records that the join message of a group goes out now.
func (a *App) noteJoinAsked(group string) {
	a.jr.mu.Lock()
	defer a.jr.mu.Unlock()
	a.noteJoinAskedLocked(group, a.cfg.Clock.Now())
}

func (a *App) noteJoinAskedLocked(group string, now time.Time) {
	if a.jr.asked == nil {
		a.jr.asked = map[string]time.Time{}
	}
	for g, t := range a.jr.asked {
		if now.Sub(t) >= joinAskMin {
			delete(a.jr.asked, g) // it no longer holds anything back
		}
	}
	a.jr.asked[group] = now
}

// claimJoinAsk reserves a repeat of a group's join message: at most one in least, up to joinAskMin.
func (a *App) claimJoinAsk(group string, now time.Time, least time.Duration) bool {
	a.jr.mu.Lock()
	defer a.jr.mu.Unlock()
	if t, ok := a.jr.asked[group]; ok && now.Sub(t) < least {
		return false
	}
	a.noteJoinAskedLocked(group, now)
	return true
}

// RetryPendingJoins sends the join message of every group that still waits for an admission again, at
// most once a minute per group. It returns how many groups were asked.
// RetryPendingJoins is the person's "send again": every waiting join whose link still holds is asked again.
func (a *App) RetryPendingJoins(ctx context.Context) int { return a.retryWaiting(ctx, false) }

// retryWaiting asks again the waiting joins; due leaves out those whose term has passed (the background repeat).
func (a *App) retryWaiting(ctx context.Context, due bool) int {
	b, cv, err := a.groupEnv()
	if err != nil {
		return 0
	}
	now := a.cfg.Clock.Now()
	n := 0
	for _, id := range b.ids() {
		if ctx.Err() != nil {
			break
		}
		r, ok := b.rec(id)
		if !ok || r.pendingUntil() == 0 || r.Until > 0 && r.Until <= now.Unix() || due && r.waitOver(now) { // the link is over, or the background repeat is past its term: nothing goes
			continue
		}
		c := convlog.Group(id)
		if cv.Log().Open(c) != nil || cv.Log().Participant(c, cv.Log().Self()) || !a.claimJoinAsk(id, now, joinAskMin) {
			continue
		}
		if cur, ok := b.rec(id); !ok || cur.Via != r.Via {
			continue // left or forgotten meanwhile: nothing goes after that
		}
		if a.askToJoin(ctx, r) {
			n++
		}
	}
	return n
}

// startJoinRetry repeats the join messages of the waiting groups at once and then every half hour or
// so, until stop; every joinBeat it sends the early repeats that are due and serves the requests of
// others that wait here.
func (a *App) startJoinRetry() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a.jr.mu.Lock()
	a.jr.stop, a.jr.done = cancel, done
	a.jr.mu.Unlock()
	go func() {
		defer close(done)
		beat := time.NewTicker(joinBeat)
		defer beat.Stop()
		for {
			a.MaintainProfiles(ctx)
			a.retryWaiting(ctx, true)
			t := time.NewTimer(joinDelay(mrand.Float64()))
			for waiting := true; waiting; {
				select {
				case <-ctx.Done():
					t.Stop()
					return
				case <-t.C:
					waiting = false
				case <-beat.C:
					a.retryEarlyJoins(ctx)
					a.serveJoinQueue(ctx)
					a.tellNobody()
				}
			}
		}
	}()
}

// stopJoinRetry ends the repeats and waits for the one going on.
func (a *App) stopJoinRetry() {
	a.jr.mu.Lock()
	stop, done := a.jr.stop, a.jr.done
	a.jr.stop, a.jr.done = nil, nil
	a.jr.mu.Unlock()
	if stop != nil {
		stop()
		<-done
	}
}
