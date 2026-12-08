package v2api

import (
	"context"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/retry"
)

// entryRetryPauses are the pauses before the next try of an entry of the user that has no session:
// 2, 5, 15, 30 and 60 seconds, then every two minutes, until it answers or is taken off the list.
var entryRetryPauses = []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second, time.Minute}

const entryRetryLast = 2 * time.Minute

func entryRetryPause(fails int) time.Duration {
	if fails < len(entryRetryPauses) {
		return entryRetryPauses[fails]
	}
	return entryRetryLast
}

// entryTry is what is known of one entry without a session.
type entryTry struct {
	fails int
	next  time.Time
}

// entryRetrier keeps the pauses of the entries that have no session. A refused handshake is a
// failed try like any other: it never switches an entry off.
type entryRetrier struct {
	mu     sync.Mutex
	jitter func(time.Duration) time.Duration // draws a pause apart; nil: the pause as it is
	st     map[string]*entryTry
}

// due says whether the entry key is to be dialed now. An entry with a session is forgotten; one seen
// for the first time waits the first pause (the dial that added it has just been made).
func (r *entryRetrier) due(key string, live bool, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if live {
		delete(r.st, key)
		return false
	}
	if r.st == nil {
		r.st = map[string]*entryTry{}
	}
	t, ok := r.st[key]
	if !ok {
		r.st[key] = &entryTry{next: now.Add(r.pause(0))}
		return false
	}
	return !now.Before(t.next)
}

// done records the result of a try of the entry key.
func (r *entryRetrier) done(key string, ok bool, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ok {
		delete(r.st, key)
		return
	}
	t := r.st[key]
	if t == nil {
		t = &entryTry{}
		if r.st == nil {
			r.st = map[string]*entryTry{}
		}
		r.st[key] = t
	}
	t.fails++
	t.next = now.Add(r.pause(t.fails))
}

func (r *entryRetrier) returned(now time.Time, spread func(time.Duration) time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.st {
		t.fails, t.next = 0, now.Add(spread(retry.ReturnSpread))
	}
}

// pause is entryRetryPause drawn apart. r.mu is held.
func (r *entryRetrier) pause(fails int) time.Duration {
	if r.jitter == nil {
		return entryRetryPause(fails)
	}
	return r.jitter(entryRetryPause(fails))
}

// keep forgets the entries that are no longer listed.
func (r *entryRetrier) keep(keys map[string]bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k := range r.st {
		if !keys[k] {
			delete(r.st, k)
		}
	}
}

// retryTarget is one entry of the user that names a device, so that its session can be seen.
type retryTarget struct {
	key  string
	live func() bool
	dial func(context.Context) bool
}

// retryTargets runs one pass over the targets: each one that is due is dialed once.
func (r *entryRetrier) retryTargets(ctx context.Context, now time.Time, targets []retryTarget) {
	keys := make(map[string]bool, len(targets))
	for _, t := range targets {
		keys[t.key] = true
	}
	r.keep(keys)
	for _, t := range targets {
		if ctx.Err() != nil {
			return
		}
		if !r.due(t.key, t.live(), now) {
			continue
		}
		r.done(t.key, t.dial(ctx), now)
	}
}

// RetryEntries dials again the entries of the user (a line or a link) that have no session, by their
// own pauses. The first dial of an entry is the one that added it; if the node refused that one
// while another node keeps the link up, nothing else would ever dial it. A bare address names no
// device, so its session cannot be seen: it is left to the keeper.
func (e *Entry) RetryEntries(ctx context.Context, now time.Time) {
	if e.boot == nil || e.rt == nil {
		return
	}
	live := func(dev [32]byte) bool {
		_, ok := e.rt.SessionEnd(v2node.DeviceID(dev))
		return ok
	}
	dial := func(ctx context.Context, en bootstrap.Entry) bool {
		rep := bootstrap.New(&keeperHost{rt: e.rt}, []bootstrap.Entry{en}, time.Now).Log(e.log).Run(ctx)
		return rep.Joined > 0
	}
	e.retry.retryTargets(ctx, now, listedTargets(e.boot, live, dial))
}

// listedTargets are the entries of the user (lines and links) that name a device and are on.
func listedTargets(boot *bootstrap.Manager, live func([32]byte) bool, dial func(context.Context, bootstrap.Entry) bool) []retryTarget {
	var targets []retryTarget
	add := func(o bootstrap.Origin) {
		if !o.Enabled {
			return
		}
		var dev [32]byte
		switch {
		case o.Entry.Kind == bootstrap.KindCard && o.Entry.Card != nil:
			dev = o.Entry.Card.DeviceID
		case o.Entry.Kind == bootstrap.KindDevice:
			dev = o.Entry.Device
		default:
			return
		}
		en := o.Entry
		targets = append(targets, retryTarget{
			key:  en.Line,
			live: func() bool { return live(dev) },
			dial: func(ctx context.Context) bool { return dial(ctx, en) },
		})
	}
	for _, o := range boot.Custom() {
		add(o)
	}
	for _, o := range boot.Linked() {
		add(o)
	}
	return targets
}
