package node

import (
	"context"
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/lan"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// The beacons dial a contact when it appears, and again only with a later beacon. The watcher does the rest: a contact
// reached through the internet or a relay gets a path over the local network in the same session, which then carries
// what is sent (auto-lan.md §5.4); a contact that no way carries to any more is dialed at once, not half a minute later.

const (
	lanWatchEvery = time.Second
	// lanHigherWait is how long the device with the higher ID leaves the dial to the other one.
	lanHigherWait = 5 * time.Second
	lanRetryFirst = 2 * time.Second
	lanRetryMost  = 30 * time.Second
)

type lanNear struct {
	ev    lan.Event // the last answer that named where to dial; no ports: only a probe of the device was heard
	lost  time.Time // since when no way carries to the device; zero: one does
	aside time.Time // since when the session sends past the local network with no path over it; zero: it does not
	next  time.Time
	pause time.Duration
	dials bool // a dial of the watcher is under way
}

// note keeps which devices are on this network and where they answered from. A probe says the first only: a path to the
// device on a marked network is a local one, but nothing is dialed before a valid ack (auto-lan.md §5.2).
func (l *LAN) note(ev lan.Event) {
	l.nearMu.Lock()
	defer l.nearMu.Unlock()
	switch ev.Kind {
	case lan.EventNearbyOn, lan.EventDial:
		if l.near == nil {
			l.near = map[DeviceID]*lanNear{}
		}
		d := DeviceID(ev.Device)
		if l.near[d] == nil {
			l.near[d] = &lanNear{}
		}
		if ev.Kind == lan.EventDial {
			l.near[d].ev = ev
			l.near[d].ev.Delay = 0
		}
	case lan.EventNearbyOff:
		delete(l.near, DeviceID(ev.Device))
	}
}

// lanTry is a dial the watcher owes: a path for the session est, or a new session when est is nil.
type lanTry struct {
	ev  lan.Event
	est *session.Established
}

// takeOver keeps the sessions with the devices on this network on it, and dials the ones no way carries to.
func (l *LAN) takeOver(ctx context.Context, allowed func() bool) {
	t := time.NewTicker(lanWatchEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			for _, try := range l.due(now, allowed) {
				// blocked or removed since it answered: its address is forgotten and nothing is sent to it
				if !l.eng.Has(try.ev.Device) {
					l.note(lan.Event{Kind: lan.EventNearbyOff, Device: try.ev.Device})
					continue
				}
				go func() {
					if try.est == nil {
						l.r.lanDial(ctx, try.ev, allowed)
					} else {
						l.r.lanAddPath(ctx, try.ev, try.est, allowed)
					}
					l.nearMu.Lock()
					defer l.nearMu.Unlock()
					if n := l.near[DeviceID(try.ev.Device)]; n != nil {
						n.dials = false
					}
				}()
			}
		}
	}
}

// due moves the sessions onto the paths they have over this network, picks the devices to dial now and sets the time of
// the next try of each. The switch and the modes are asked before the lock: the settings are the application's.
func (l *LAN) due(now time.Time, allowed func() bool) (out []lanTry) {
	may := allowed()
	l.nearMu.Lock()
	defer l.nearMu.Unlock()
	for d, n := range l.near {
		var try lanTry
		var since time.Time
		if l.r.hasPath(d) {
			n.lost = time.Time{}
			est := l.r.liveMainSession(d)
			if est == nil || est.Session == nil {
				continue
			}
			if l.sendsOnLANLocked(d, est.Session) {
				n.aside, n.next, n.pause = time.Time{}, time.Time{}, 0
				continue
			}
			if !may {
				continue
			}
			if id, ok := l.lanPathLocked(d, est.Session); ok {
				// one that is not proven yet, or is failing, is waited for: the mux decides when it carries
				est.Session.PreferPath(id)
				n.aside = time.Time{}
				continue
			}
			if !est.HasFeature(frame.FeaturePathMigration) || l.r.cfg.Profile.LowPower {
				continue
			}
			if n.aside.IsZero() {
				n.aside = now
			}
			try.est, since = est, n.aside
		} else {
			n.aside = time.Time{}
			if n.lost.IsZero() {
				n.lost = now
			}
			since = n.lost
		}
		self := l.r.cfg.Device.ID()
		if string(self[:]) > string(d[:]) && now.Sub(since) < lanHigherWait {
			continue
		}
		if len(n.ev.Ports) == 0 || n.dials || now.Before(n.next) {
			continue
		}
		n.pause = min(max(2*n.pause, lanRetryFirst), lanRetryMost)
		n.next, n.dials = now.Add(n.pause), true
		try.ev = n.ev
		out = append(out, try)
	}
	return out
}

// sendsOnLANLocked says whether the path in use goes over a marked network. nearMu is held.
func (l *LAN) sendsOnLANLocked(d DeviceID, s *mux.Session) bool {
	id, kind, ok := s.ActivePath()
	return ok && kind == mux.PathDirect && l.ownAddrLocked(d, l.r.pathAddr(s, id))
}

// lanPathLocked is a direct path of the session over a marked network. nearMu is held.
func (l *LAN) lanPathLocked(d DeviceID, s *mux.Session) (uint64, bool) {
	for _, id := range s.PathsOfKind(mux.PathDirect) {
		if l.ownAddrLocked(d, l.r.pathAddr(s, id)) {
			return id, true
		}
	}
	return 0, false
}

// dropPaths closes the paths the live sessions have over the marked networks, each session going on over
// another of its paths; a session that has no other one is closed and dialed anew, by the route of the moment.
// It is for the choice of "relay only", and runs before the tick that forgets the networks.
func (l *LAN) dropPaths() {
	type local struct {
		est *session.Established
		id  uint64
	}
	var all []local
	l.nearMu.Lock()
	for d := range l.near {
		est := l.r.liveMainSession(d)
		if est == nil || est.Session == nil {
			continue
		}
		for _, id := range est.Session.PathsOfKind(mux.PathDirect) {
			if l.ownAddrLocked(d, l.r.pathAddr(est.Session, id)) {
				all = append(all, local{est, id})
			}
		}
	}
	l.nearMu.Unlock()
	var only []*session.Established
	for _, p := range all {
		// the one refusal to abandon a path that is there: it is the only one
		if err := p.est.Session.AbandonPath(p.id, 0); err != nil && !errors.Is(err, mux.ErrNoPath) {
			only = append(only, p.est)
		}
	}
	if len(only) == 0 || !l.r.track() {
		return
	}
	go func() {
		defer l.r.wg.Done()
		l.Poke() // the sockets close first: the contact does not meet this node on the network again
		for _, est := range only {
			l.r.redialClosed(est)
		}
	}()
}

// redialClosed ends a session at once and dials its device again.
func (r *Runtime) redialClosed(est *session.Established) {
	closeAtOnce(est)
	ctx, cancel := context.WithTimeout(r.ctx, dialFlightTerm)
	defer cancel()
	if _, _, err := r.establishedReplacing(ctx, DeviceID(est.Peer.DeviceID), DialOpt{}, est); err != nil {
		r.log.Debug("node: no way to a contact past the local network", "err", err)
	}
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
