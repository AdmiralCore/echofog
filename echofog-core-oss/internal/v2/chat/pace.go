package chat

import (
	"context"
	"sync"
	"time"
)

// A session takes DeliverRate DELIVER frames a second and closes the others unanswered. A sender with more to say, a
// space's history handed to a newcomer, keeps under that itself: a letter turned away waits for seconds while later
// ones move the ratchet on, and may not open when it comes at last.
const (
	// paceDelivers is how many letters go to a device in any paceWindow: under DeliverRate, so that letters that bunch
	// up on the way still fit, and what does not wait has room.
	paceDelivers = DeliverRate * 4 / 5
	paceWindow   = time.Second
	// paceDevices is how many devices are counted before those long quiet are forgotten.
	paceDevices = 64
)

type urgentKey struct{}

// urgent marks a DELIVER that does not wait for the rate of a session: what a call or a window says now.
func urgent(ctx context.Context) context.Context { return context.WithValue(ctx, urgentKey{}, true) }

// isUrgent reports whether the DELIVER of ctx does not wait.
func isUrgent(ctx context.Context) bool { return ctx.Value(urgentKey{}) != nil }

// pageQueue is how many pages of a space may wait for their turns to one device.
const pageQueue = 256

type pagedKey struct{}

// paged marks a DELIVER of a page or a comparison of a space: the letters of people go before it.
func paged(ctx context.Context) context.Context { return context.WithValue(ctx, pagedKey{}, true) }

// isPaged reports whether the DELIVER of ctx is a page.
func isPaged(ctx context.Context) bool { return ctx.Value(pagedKey{}) != nil }

// turn is the place of one DELIVER: ready is closed when it may go.
type turn struct{ ready chan struct{} }

// ask gives the DELIVER of ctx its place among those to the device; false: it takes none.
func (p *pacer) ask(context.Context, [32]byte) (*turn, bool) {
	t := &turn{ready: make(chan struct{})}
	close(t.ready)
	return t, true
}

// pacer gives the DELIVERs to each device their turns, in the order they asked.
type pacer struct {
	// now and after are the clock (AD13); nil means the one of the system.
	now   func() time.Time
	after func(d time.Duration, f func()) (stop func())

	mu    sync.Mutex
	turns map[[32]byte][]time.Time // the turns given lately, oldest first
}

// take gives a turn at or after now. false: it is later than ctx lasts, and none is given. An urgent one is now, and
// is counted.
func (p *pacer) take(ctx context.Context, device [32]byte, now time.Time) (time.Time, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.turns == nil {
		p.turns = map[[32]byte][]time.Time{}
	}
	if len(p.turns) >= paceDevices {
		for d, ts := range p.turns {
			if len(ts) == 0 || now.Sub(ts[len(ts)-1]) >= paceWindow {
				delete(p.turns, d)
			}
		}
	}
	ts := p.turns[device]
	for len(ts) > 0 && now.Sub(ts[0]) >= paceWindow {
		ts = ts[1:]
	}
	at := now
	if len(ts) >= paceDelivers && !isUrgent(ctx) {
		if free := ts[len(ts)-paceDelivers].Add(paceWindow); free.After(at) {
			at = free
		}
		if end, ok := ctx.Deadline(); ok && !at.Before(end) {
			p.turns[device] = ts
			return time.Time{}, false
		}
	}
	// an urgent one goes before those that wait: it takes its place among them
	i := len(ts)
	for i > 0 && ts[i-1].After(at) {
		i--
	}
	p.turns[device] = append(ts[:i:i], append([]time.Time{at}, ts[i:]...)...)
	return at, true
}

// giveBack returns the turn of a DELIVER that was not sent.
func (p *pacer) giveBack(device [32]byte, at time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ts := p.turns[device]
	for i := len(ts) - 1; i >= 0; i-- {
		if ts[i].Equal(at) {
			p.turns[device] = append(ts[:i:i], ts[i+1:]...)
			return
		}
	}
}
