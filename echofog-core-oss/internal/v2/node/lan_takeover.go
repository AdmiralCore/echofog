package node

import (
	"context"
	"time"

	"github.com/echofog/echofog-core/internal/v2/lan"
)

// The beacons dial a contact when it appears, and again only with a later beacon. A contact that was
// then reached through the internet is left on that way; when the way dies, the LAN has to take over
// at once, not half a minute later.

const (
	lanWatchEvery = time.Second
	// lanHigherWait is how long the device with the higher ID leaves the dial to the other one.
	lanHigherWait = 5 * time.Second
	lanRetryFirst = 2 * time.Second
	lanRetryMost  = 30 * time.Second
)

type lanNear struct {
	ev    lan.Event // the last answer that named where to dial
	lost  time.Time // since when no way carries to the device; zero: one does
	next  time.Time
	pause time.Duration
	dials bool // a dial of the watcher is under way
}

// note keeps where the devices on this network answered from.
func (l *LAN) note(ev lan.Event) {
	l.nearMu.Lock()
	defer l.nearMu.Unlock()
	switch ev.Kind {
	case lan.EventDial:
		if l.near == nil {
			l.near = map[DeviceID]*lanNear{}
		}
		d := DeviceID(ev.Device)
		if l.near[d] == nil {
			l.near[d] = &lanNear{}
		}
		l.near[d].ev = ev
		l.near[d].ev.Delay = 0
	case lan.EventNearbyOff:
		delete(l.near, DeviceID(ev.Device))
	}
}

// takeOver dials the devices on this network that no way carries to any more.
func (l *LAN) takeOver(ctx context.Context, allowed func() bool) {
	t := time.NewTicker(lanWatchEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			for _, ev := range l.due(now) {
				go func() {
					l.r.lanDial(ctx, ev, allowed)
					l.nearMu.Lock()
					defer l.nearMu.Unlock()
					if n := l.near[DeviceID(ev.Device)]; n != nil {
						n.dials = false
					}
				}()
			}
		}
	}
}

// due picks the devices to dial now and sets the time of the next try of each.
func (l *LAN) due(now time.Time) (out []lan.Event) {
	l.nearMu.Lock()
	defer l.nearMu.Unlock()
	for d, n := range l.near {
		if l.r.hasPath(d) {
			n.lost, n.next, n.pause = time.Time{}, time.Time{}, 0
			continue
		}
		if n.lost.IsZero() {
			n.lost = now
		}
		self := l.r.cfg.Device.ID()
		if string(self[:]) > string(d[:]) && now.Sub(n.lost) < lanHigherWait {
			continue
		}
		if n.dials || now.Before(n.next) {
			continue
		}
		n.pause = min(max(2*n.pause, lanRetryFirst), lanRetryMost)
		n.next, n.dials = now.Add(n.pause), true
		out = append(out, n.ev)
	}
	return out
}

// hasPath says whether a session of the main identity to the device carries now.
func (r *Runtime) hasPath(peer DeviceID) bool {
	est := r.liveMainSession(peer)
	if est == nil {
		return false
	}
	_, _, ok := est.Paths()
	return ok
}
