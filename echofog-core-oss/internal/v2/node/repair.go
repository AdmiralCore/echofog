package node

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// Repair of a session left without a working path (T3.13). When the active path of a session is
// declared failing and no healthy path can take over, the dialer does not wait for the path to
// die (a minute) and the session to be closed (another minute): it opens a replacement at once,
// as a new path when path-migration was negotiated and as a new session otherwise. The attempts
// are spaced (one in flight, exponentially, six at most) and their failures are not the H15 penalty
// signal: the pair worked a moment ago, the network is what is away, and a backoff that doubles
// with every failure inside the outage would turn seconds into minutes.
const (
	repairAttempts = 6
	repairBase     = time.Second
	repairCap      = 8 * time.Second
	// repairPathTries is how many times a new path is tried before the session is given up for a
	// new one: a peer that lost the session during the outage refuses every PATH_BIND.
	repairPathTries = 2
)

// pathFailing is the reaction to mux.Session.SetOnPathFailing.
func (r *Runtime) pathFailing(s *mux.Session, f mux.PathFailure) {
	r.tracePathFailing(s.SID(), f.Kind)
	est := r.establishedOf(s)
	if est == nil || est.Role != session.RoleInitiator {
		// The accepting side has nothing to dial with in general; the dialer repairs.
		return
	}
	if f.Kind == mux.PathRelay && est.Kind == mux.PathRelay {
		// a relay that went silent: the new circuit is asked of another one first
		r.relayc.markRelayDead(est.Peer.DeviceID)
	}
	r.startRepair(est)
}

func (r *Runtime) establishedOf(s *mux.Session) *session.Established {
	table := r.table
	if table == nil {
		return nil
	}
	for _, est := range table.Sessions() {
		if est != nil && est.Session == s {
			return est
		}
	}
	return nil
}

// startRepair runs one repair per session, tracked by the runtime.
func (r *Runtime) startRepair(est *session.Established) {
	r.pathsMu.Lock()
	if r.repairing[est.SID] {
		r.pathsMu.Unlock()
		return
	}
	r.repairing[est.SID] = true
	r.pathsMu.Unlock()
	done := func() {
		r.pathsMu.Lock()
		delete(r.repairing, est.SID)
		r.pathsMu.Unlock()
	}
	if !r.track() {
		done()
		return
	}
	go func() {
		defer r.wg.Done()
		defer done()
		r.repair(est)
	}()
}

func (r *Runtime) repair(est *session.Established) {
	ctx := r.ctx
	if ctx == nil {
		return
	}
	delay := repairBase
	// A session that was dialed through a relay is repaired with a new circuit: its peer has no
	// address to dial, or none that worked.
	relayed := est.Kind == mux.PathRelay && est.HasFeature(frame.FeaturePathMigration)
	refused := 0
	for try := 0; try < repairAttempts; try++ {
		if try > 0 {
			if !r.repairWait(ctx, jittered(delay)) {
				return
			}
			delay = min(2*delay, repairCap)
		}
		select {
		case <-est.Session.Done():
			return
		default:
		}
		if est.Session.GoingAway() || r.reachCut(est) || (try > 0 && r.sessionHealthy(est.Session)) {
			return // the path came back, or the session is draining or cut on purpose
		}
		opt := r.repairOptFor(est.SID)
		opt.repair = true
		if opt.Card == nil {
			opt.Card = r.repairCard(est.SID)
		}
		if est.Kind == mux.PathRelay && !relayed && !est.Session.Healthy() && r.noLivePath(est) {
			if err := r.redialRelayed(ctx, est, opt); err != nil {
				r.log.Debug("node: no new relayed session yet", "err", err)
				continue
			}
			return
		}
		if relayed && refused < repairPathTries {
			err := r.replaceCircuit(ctx, est)
			if err == nil {
				return
			}
			if errors.Is(err, errRelayBind) {
				refused++ // the peer may have lost the session: a new one follows
			}
			// No circuit yet (the relay or the peer is not back): the session is kept.
			r.log.Debug("node: no new relay circuit yet", "err", err)
			continue
		}
		if est.HasFeature(frame.FeaturePathMigration) && try < repairPathTries {
			// The new path becomes the active one; the failing path stays a standby until it
			// recovers or dies.
			if _, err := r.addPathTo(ctx, est, opt, true); err == nil {
				return
			}
			continue
		}
		// No path-migration: the session cannot take another carrier. End it and dial a new one;
		// streams on it were lost with the path anyway.
		r.traceCloser(est.SID, "repair")
		_ = est.Session.Close()
		if _, _, err := r.established(ctx, DeviceID(est.Peer.DeviceID), opt); err == nil {
			return
		}
	}
}

// repairWait waits d on the runtime's clock; false when the runtime stops first.
func (r *Runtime) repairWait(ctx context.Context, d time.Duration) bool {
	fired := make(chan struct{})
	t := r.carrierClock.AfterFunc(d, func() { close(fired) })
	select {
	case <-fired:
		return true
	case <-ctx.Done():
		if t != nil {
			t.Stop()
		}
		return false
	}
}

// jittered spreads d by +-20 % (AD13).
func jittered(d time.Duration) time.Duration {
	return time.Duration(float64(d) * (0.8 + 0.4*rand.Float64()))
}

// repairOptFor is what a repair of the session dials with: the runtime's repair options, plus the
// Explicit mark of the dial that opened the session, so a peer the user named keeps the T6.4
// exemption on its redials while D21 still applies (draft join-policy.md §1.3).
func (r *Runtime) repairOptFor(sid [16]byte) DialOpt {
	opt := r.repairOpt
	r.pathsMu.Lock()
	if r.sessionExplicit[sid] {
		opt.Explicit = true
	}
	if r.sessionEntry[sid] {
		opt.ListEntry = true // an entry's session is brought back as one
	}
	r.pathsMu.Unlock()
	return opt
}

// rememberEntryDial marks a session a dial of an entry opened, for its repairs.
func (r *Runtime) rememberEntryDial(est *session.Established, opt DialOpt) {
	if !opt.EntryNode && !opt.ListEntry || est == nil || est.Session == nil {
		return
	}
	r.pathsMu.Lock()
	defer r.pathsMu.Unlock()
	if r.sessionEntry == nil {
		r.sessionEntry = map[[16]byte]bool{}
	}
	r.sessionEntry[est.SID] = true
}

// repairCard is the card the session was dialed with; nil when unknown.
func (r *Runtime) repairCard(sid [16]byte) *objects.Card {
	r.pathsMu.Lock()
	defer r.pathsMu.Unlock()
	return r.sessionCards[sid]
}

// rememberCard keeps the card a dialed session was opened with until the session ends, so a
// repair can dial again without finding the card in the card book.
func (r *Runtime) rememberCard(est *session.Established, card *objects.Card, explicit bool) {
	if est == nil || est.Session == nil || card == nil || est.Role != session.RoleInitiator {
		return
	}
	r.pathsMu.Lock()
	if r.sessionCards == nil {
		r.sessionCards = map[[16]byte]*objects.Card{}
	}
	r.sessionCards[est.SID] = card
	if explicit {
		if r.sessionExplicit == nil {
			r.sessionExplicit = map[[16]byte]bool{}
		}
		r.sessionExplicit[est.SID] = true // a repair of this session stays explicit (T6.4 only; D21 applies)
	}
	r.pathsMu.Unlock()
	select {
	case <-est.Session.Done():
		r.forgetCard(est.SID)
	default:
	}
}

func (r *Runtime) forgetCard(sid [16]byte) {
	r.pathsMu.Lock()
	delete(r.sessionCards, sid)
	delete(r.sessionExplicit, sid)
	delete(r.sessionEntry, sid)
	r.pathsMu.Unlock()
}

// sessionHealthy says whether some path of the session works again.
func (r *Runtime) sessionHealthy(s *mux.Session) bool {
	if r.healthyFn != nil {
		return r.healthyFn(s)
	}
	return s.Healthy()
}
