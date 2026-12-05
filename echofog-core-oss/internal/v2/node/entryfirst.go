package node

import (
	"math/rand/v2"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/session"
)

const (
	// firstEntryPause is the pause of a carrier pair of a listed entry while the node never had a
	// session, spread by 30 % either way: one lost first dial must not keep a new node out for the
	// two minutes of the ordinary backoff (H15). It does not grow until the first session.
	firstEntryPause = 15 * time.Second
	// firstEntryHold is how long a pair stays so after the last try of the entry.
	firstEntryHold = 2 * time.Minute
)

// holdFirstEntry keeps the pauses of the pairs of a listed entry short while the node never had a
// session. It returns the longest of them, or zero once the node has had one.
func (r *Runtime) holdFirstEntry(attempts []carrier.Attempt) time.Duration {
	if r.hadFirstSession() {
		return 0
	}
	var longest time.Duration
	for _, a := range attempts {
		if a.Kind != carrier.AttemptCarrier || a.Addr == nil {
			continue
		}
		pair := pairOfAttempt(a)
		r.pathsMu.Lock()
		pause, known := r.firstPairs[pair]
		if !known && len(r.firstPairs) < maxEntryPairs {
			pause, known = firstEntryPause*7/10+rand.N(firstEntryPause*6/10), true
			if r.firstPairs == nil {
				r.firstPairs = map[session.Pair]time.Duration{}
			}
			r.firstPairs[pair] = pause
		}
		r.pathsMu.Unlock()
		if known {
			r.policy.HoldFirst(pair, pause, firstEntryHold)
			longest = max(longest, pause)
		}
	}
	return longest
}

// noteFirstSession ends the short pauses of the entries: from the first session on they are paused
// like any other pair.
func (r *Runtime) noteFirstSession() {
	if r.hadSession.Swap(true) {
		return
	}
	r.pathsMu.Lock()
	pairs := r.firstPairs
	r.firstPairs = nil
	r.pathsMu.Unlock()
	for pair := range pairs {
		r.policy.HoldShort(pair, 0, 0)
	}
}

func (r *Runtime) hadFirstSession() bool {
	return r.hadSession.Load() || (r.table != nil && len(r.table.Sessions()) > 0)
}

// FirstEntryRetry is how long until a listed entry may be tried again, while the node never had a
// session and the pair of one of them is paused. The connection keeper dials then.
func (r *Runtime) FirstEntryRetry() (time.Duration, bool) {
	if r.hadFirstSession() {
		return 0, false
	}
	r.pathsMu.Lock()
	pairs := make([]session.Pair, 0, len(r.firstPairs))
	for pair := range r.firstPairs {
		pairs = append(pairs, pair)
	}
	r.pathsMu.Unlock()
	var wait time.Duration
	found := false
	for _, pair := range pairs {
		until, closed := r.policy.Backoff(pair)
		if !closed {
			continue
		}
		if d := until.Sub(r.carrierClock.Now()); !found || d < wait {
			wait, found = d, true
		}
	}
	return wait, found
}

// noteEntryRetry writes why a try of a listed entry failed and how soon its pair opens again; the
// line names no address.
func (r *Runtime) noteEntryRetry(pause time.Duration, err error) {
	if pause > 0 {
		r.log.Info("entry: retry", "reason", DialFailureClass(err), "pause", pause.Round(time.Second))
	}
}
