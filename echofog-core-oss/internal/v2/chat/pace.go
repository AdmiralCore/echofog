package chat

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

// A session takes DeliverRate DELIVER frames a second and closes the others unanswered. A sender with more to say, a
// space's history handed to a newcomer, keeps under that itself: a letter turned away waits for seconds while later
// ones move the ratchet on, and may not open when it comes at last. What waits goes in two classes: the letters of
// people before the pages and comparisons of spaces, which get one turn in pageEvery all the same.
const (
	// paceDelivers is how many DELIVERs go to a device in any paceWindow: under DeliverRate, so that those that bunch
	// up on the way still fit, and what does not wait has room.
	paceDelivers = DeliverRate * 4 / 5
	paceWindow   = time.Second
	// paceDevices is how many devices are counted before those long quiet are forgotten.
	paceDevices = 64
	// pageEvery: of that many turns given while pages wait, one at least is a page's.
	pageEvery = 4
	// pageQueue is how many pages may wait for their turns to one device: sixteen seconds of them when nothing else
	// is said, a minute at the least share. What is over it is not tried over a session, and takes the mailbox or
	// comes again later.
	pageQueue = 256
)

type urgentKey struct{}

// urgent marks a DELIVER that does not wait for the rate of a session: a call.
func urgent(ctx context.Context) context.Context { return context.WithValue(ctx, urgentKey{}, true) }

// isUrgent reports whether the DELIVER of ctx does not wait.
func isUrgent(ctx context.Context) bool { return ctx.Value(urgentKey{}) != nil }

type pagedKey struct{}

// paged marks a DELIVER of a page or a comparison of a space: the letters of people go before it.
func paged(ctx context.Context) context.Context { return context.WithValue(ctx, pagedKey{}, true) }

// isPaged reports whether the DELIVER of ctx is a page.
func isPaged(ctx context.Context) bool { return ctx.Value(pagedKey{}) != nil }

// turn is the place of one DELIVER: ready is closed when it may go.
type turn struct {
	ready chan struct{}
	at    time.Time // when it was given; read after ready
}

// line is the turns to one device.
type line struct {
	given          []time.Time // the turns given lately, oldest first
	letters, pages []*turn     // those that wait, in the order they asked
	ahead          int         // letters that went since the last page, while pages waited
	timed          time.Time   // when the timer comes, zero without one
	stop           func()      // stops it
}

// pacer gives the DELIVERs to each device their turns.
type pacer struct {
	// now and after are the clock (AD13); nil means the one of the system.
	now   func() time.Time
	after func(d time.Duration, f func()) (stop func())

	mu    sync.Mutex
	lines map[[32]byte]*line
}

func (p *pacer) clock() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

func (p *pacer) timer(d time.Duration, f func()) (stop func()) {
	if p.after != nil {
		return p.after(d, f)
	}
	t := time.AfterFunc(d, f)
	return func() { t.Stop() }
}

// ask gives the DELIVER of ctx its place among those to the device. false: it takes none, as the pages that wait are
// pageQueue already, or its turn cannot come while ctx lasts. An urgent one goes at once, and is counted.
func (p *pacer) ask(ctx context.Context, device [32]byte) (*turn, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.clock()
	if p.lines == nil {
		p.lines = map[[32]byte]*line{}
	}
	l := p.lines[device]
	if l == nil {
		if len(p.lines) >= paceDevices {
			p.forgetLocked(now)
		}
		l = &line{}
		p.lines[device] = l
	}
	l.trim(now)
	t := &turn{ready: make(chan struct{})}
	if isUrgent(ctx) {
		l.give(t, now)
		return t, true
	}
	q := &l.letters
	if isPaged(ctx) {
		if q = &l.pages; len(*q) >= pageQueue {
			return nil, false
		}
	}
	// at the earliest, those of its class that wait go first
	if end, ok := ctx.Deadline(); ok && !l.earliest(len(*q), now).Before(end) {
		return nil, false
	}
	*q = append(*q, t)
	p.serveLocked(l, now)
	return t, true
}

// leave takes back the turn of a DELIVER that was not sent, given or still waited for.
func (p *pacer) leave(device [32]byte, t *turn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	l := p.lines[device]
	if l == nil {
		return
	}
	same := func(o *turn) bool { return o == t }
	select {
	case <-t.ready:
		if i := slices.IndexFunc(l.given, t.at.Equal); i >= 0 {
			l.given = slices.Delete(l.given, i, i+1)
		}
	default:
		l.letters = slices.DeleteFunc(l.letters, same)
		l.pages = slices.DeleteFunc(l.pages, same)
	}
	now := p.clock()
	l.trim(now)
	p.serveLocked(l, now)
}

// wait gives a DELIVER its turn and returns when it may go. ErrNotConnected: it was not tried, as it has no place
// or ctx ran out of time before its turn.
func (p *pacer) wait(ctx context.Context, device [32]byte) (*turn, error) {
	t, ok := p.ask(ctx, device)
	if !ok {
		return nil, ErrNotConnected
	}
	select {
	case <-t.ready:
		return t, nil
	default:
	}
	select {
	case <-t.ready:
		return t, nil
	case <-ctx.Done():
		p.leave(device, t)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, ErrNotConnected
		}
		return nil, ctx.Err()
	}
}

// serveLocked gives the turns that are free to those that wait, and sets the timer for the next. p.mu is held.
func (p *pacer) serveLocked(l *line, now time.Time) {
	for len(l.given) < paceDelivers && len(l.letters)+len(l.pages) > 0 {
		q := &l.letters
		if len(l.pages) > 0 && (len(l.letters) == 0 || l.ahead >= pageEvery-1) {
			q, l.ahead = &l.pages, 0
		} else if len(l.pages) > 0 {
			l.ahead++
		}
		t := (*q)[0]
		*q = (*q)[1:]
		l.give(t, now)
	}
	if len(l.letters)+len(l.pages) == 0 {
		return
	}
	next := l.earliest(0, now)
	if !l.timed.IsZero() {
		if !l.timed.After(next) {
			return
		}
		l.stop()
	}
	l.timed = next
	l.stop = p.timer(next.Sub(now), func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		now := p.clock()
		if !l.timed.After(now) {
			l.timed = time.Time{}
		}
		l.trim(now)
		p.serveLocked(l, now)
	})
}

// forgetLocked drops the devices that have nothing waiting and were given nothing lately. p.mu is held.
func (p *pacer) forgetLocked(now time.Time) {
	for d, l := range p.lines {
		if l.trim(now); len(l.given)+len(l.letters)+len(l.pages) == 0 {
			delete(p.lines, d)
		}
	}
}

func (l *line) give(t *turn, now time.Time) {
	t.at = now
	l.given = append(l.given, now)
	close(t.ready)
}

// trim forgets the turns given a window ago.
func (l *line) trim(now time.Time) {
	for len(l.given) > 0 && now.Sub(l.given[0]) >= paceWindow {
		l.given = l.given[1:]
	}
}

// earliest is when the turn can come that has n others before it.
func (l *line) earliest(n int, now time.Time) time.Time {
	given := slices.Clone(l.given)
	at := now
	for range n + 1 {
		if len(given) >= paceDelivers {
			if free := given[len(given)-paceDelivers].Add(paceWindow); free.After(at) {
				at = free
			}
		}
		given = append(given, at)
	}
	return at
}
