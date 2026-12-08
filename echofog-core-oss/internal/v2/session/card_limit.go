package session

import (
	"sync"
	"time"
)

// The CARD_UPDATE frames one session takes (objects.md §3.6): a card changes when a node's addresses or keys do, so a
// few at once and then rarely. What is over the limit is dropped before its signature is checked.
const (
	cardUpdateBurst = 3
	cardUpdateEvery = 10 * time.Second
	// cardDropNotice is how often one session's drops are written to the journal.
	cardDropNotice = time.Minute
)

// cardGate is the allowance of one session.
type cardGate struct {
	mu   sync.Mutex
	full time.Time // when the allowance is whole again
	told time.Time // the last line about a drop
}

// take says whether one more card is taken now, and for a dropped one whether to write it down.
func (g *cardGate) take(now time.Time) (ok, tell bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.full.Before(now) {
		g.full = now
	}
	if g.full.Sub(now) <= (cardUpdateBurst-1)*cardUpdateEvery {
		g.full = g.full.Add(cardUpdateEvery)
		return true, false
	}
	if !g.told.IsZero() && now.Sub(g.told) < cardDropNotice {
		return false, false
	}
	g.told = now
	return false, true
}
