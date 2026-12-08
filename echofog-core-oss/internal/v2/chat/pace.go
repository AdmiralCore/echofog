package chat

import (
	"context"
	"errors"
	"sync"
	"time"
)

// A session takes DeliverRate DELIVER frames a second and closes the others unanswered. A sender with more to say, a
// space's history handed to a newcomer, keeps under that itself: a letter turned away waits for seconds while later
// ones move the ratchet on, and may not open when it comes at last.
//
// Every DELIVER to a device is counted in one window, whatever it carries. Those that wait are served by class: what a
// call says now, then the letter of a person, then what the service says (receipts, controls), then the catch-up of a
// space (events, pages of history). Within a class, in the order they asked.
const (
	// paceDelivers is how many letters go to a device in any paceWindow: under DeliverRate, so that letters that bunch
	// up on the way still fit, and what does not wait has room.
	paceDelivers = DeliverRate * 4 / 5
	paceWindow   = time.Second
	// paceDevices is how many devices are counted before those long quiet are forgotten.
	paceDevices = 64
	// paceWaitersDevice and paceWaitersAll bound the catch-up DELIVERs that wait for their turn, to one device and in
	// all: past them the DELIVER is refused at once, ErrPaceFull, and its item tries again later. The rest (a call, a
	// letter of a person, the service) have as much again, so that catch-up never takes their room.
	paceWaitersDevice = 256
	paceWaitersAll    = 2048
)

// ErrPaceFull is a DELIVER refused because too many wait for a turn.
var ErrPaceFull = errors.New("chat: too many DELIVERs wait for their turn")

// Classes of a DELIVER, the lower first.
const (
	classUrgent  = iota // what a call or a window says now: not held back by the pace, only by the session's rate
	classHuman          // the letter of a person
	classService        // a receipt, a control, a request for an address
	classBulk           // the catch-up of a space: events, pages of history
)

type urgentKey struct{}
type classKey struct{}

// urgent marks a DELIVER that does not wait for the pace of a session: what a call or a window says now.
func urgent(ctx context.Context) context.Context { return context.WithValue(ctx, urgentKey{}, true) }

// isUrgent reports whether the DELIVER of ctx does not wait.
func isUrgent(ctx context.Context) bool { return ctx.Value(urgentKey{}) != nil }

// withClass marks the class of the DELIVER of ctx (a class of the letters that wait; urgent is marked by urgent).
func withClass(ctx context.Context, c int) context.Context {
	return context.WithValue(ctx, classKey{}, c)
}

// classOf is the class of the DELIVER of ctx: a letter of a person when nothing says otherwise.
func classOf(ctx context.Context) int {
	if isUrgent(ctx) {
		return classUrgent
	}
	if c, ok := ctx.Value(classKey{}).(int); ok {
		return c
	}
	return classHuman
}

type waiter struct {
	class int
	seq   uint64
}

func (w *waiter) before(o *waiter) bool {
	return w.class < o.class || w.class == o.class && w.seq < o.seq
}

// paceDevice is what one device has been given and who waits for it.
type paceDevice struct {
	turns   []time.Time // the turns given lately, oldest first
	waiting []*waiter
	bulk    int           // of them, catch-up
	changed chan struct{} // closed when what a waiter waits for may have changed
}

func (d *paceDevice) signal() {
	if d.changed != nil {
		close(d.changed)
	}
	d.changed = make(chan struct{})
}

// leave removes a waiter, who is gone or has its turn.
func (p *pacer) leave(d *paceDevice, w *waiter) bool {
	for i, o := range d.waiting {
		if o == w {
			d.waiting = append(d.waiting[:i:i], d.waiting[i+1:]...)
			p.waiters--
			if w.class == classBulk {
				p.bulk--
				d.bulk--
			}
			return true
		}
	}
	return false
}

// pacer gives the DELIVERs to each device their turns.
type pacer struct {
	mu      sync.Mutex
	devices map[[32]byte]*paceDevice
	waiters int // all that wait
	bulk    int // of them, catch-up
	seq     uint64
}

func (p *pacer) device(device [32]byte, now time.Time) *paceDevice {
	if p.devices == nil {
		p.devices = map[[32]byte]*paceDevice{}
	}
	if len(p.devices) >= paceDevices {
		for k, d := range p.devices {
			if len(d.waiting) == 0 && (len(d.turns) == 0 || now.Sub(d.turns[len(d.turns)-1]) >= paceWindow) {
				delete(p.devices, k)
			}
		}
	}
	d := p.devices[device]
	if d == nil {
		d = &paceDevice{changed: make(chan struct{})}
		p.devices[device] = d
	}
	for len(d.turns) > 0 && now.Sub(d.turns[0]) >= paceWindow {
		d.turns = d.turns[1:]
	}
	return d
}

// take gives a turn, and waits for it as long as ctx lasts. now and sleep are the clock. The turn comes at the time it
// returns. ErrNotConnected: it is later than ctx lasts, and none is given. A turn is counted when it is given; an
// urgent one is given as long as the session's rate holds, whatever waits.
func (p *pacer) take(ctx context.Context, device [32]byte, now func() time.Time, sleep func(time.Duration) <-chan time.Time) (time.Time, error) {
	w := &waiter{class: classOf(ctx)}
	limit := paceDelivers
	if w.class == classUrgent {
		limit = DeliverRate
	}
	queued := false
	for {
		p.mu.Lock()
		t := now()
		d := p.device(device, t)
		ahead := 0
		for _, o := range d.waiting {
			if o != w && o.before(w) {
				ahead++
			}
		}
		if len(d.turns) < limit && ahead == 0 {
			if queued {
				p.leave(d, w)
			}
			d.turns = append(d.turns, t)
			d.signal()
			p.mu.Unlock()
			return t, nil
		}
		if !queued {
			full := p.waiters >= 2*paceWaitersAll || len(d.waiting) >= 2*paceWaitersDevice
			if w.class == classBulk {
				full = p.bulk >= paceWaitersAll || d.bulk >= paceWaitersDevice
			}
			if full {
				p.mu.Unlock()
				return time.Time{}, ErrPaceFull
			}
			if w.class == classBulk {
				p.bulk++
				d.bulk++
			}
			p.seq++
			w.seq = p.seq
			d.waiting = append(d.waiting, w)
			p.waiters++
			queued = true
		}
		free := t
		if len(d.turns) >= limit {
			free = d.turns[len(d.turns)-limit].Add(paceWindow)
		}
		// no earlier than those before it, which take paceDelivers a window
		est := free.Add(time.Duration(ahead/limit) * paceWindow)
		if end, ok := ctx.Deadline(); ok && !est.Before(end) {
			p.leave(d, w)
			d.signal()
			p.mu.Unlock()
			return time.Time{}, ErrNotConnected
		}
		changed := d.changed
		var timer <-chan time.Time
		if ahead == 0 && free.After(t) {
			timer = sleep(free.Sub(t))
		}
		p.mu.Unlock()
		select {
		case <-timer:
		case <-changed:
		case <-ctx.Done():
			p.mu.Lock()
			if p.leave(d, w) {
				d.signal()
			}
			p.mu.Unlock()
			return time.Time{}, ctx.Err()
		}
	}
}

// giveBack returns the turn of a DELIVER that was not sent.
func (p *pacer) giveBack(device [32]byte, at time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	d := p.devices[device]
	if d == nil {
		return
	}
	for i := len(d.turns) - 1; i >= 0; i-- {
		if d.turns[i].Equal(at) {
			d.turns = append(d.turns[:i:i], d.turns[i+1:]...)
			d.signal()
			return
		}
	}
}

// waitingFor is how many DELIVERs to the device wait for their turn.
func (p *pacer) waitingFor(device [32]byte) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if d := p.devices[device]; d != nil {
		return len(d.waiting)
	}
	return 0
}
