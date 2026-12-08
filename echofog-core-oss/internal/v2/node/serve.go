package node

import (
	"context"
	"errors"
	"net/netip"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// beforeAdd is a test seam that runs right before an accepted session enters the table.
var beforeAdd atomic.Pointer[func(*session.Established)]

// beforeServe is a test seam of ensureServing: stage 0 runs after the session was claimed and before
// the service goroutine is counted, stage 1 runs inside that goroutine.
var beforeServe atomic.Pointer[func(stage int)]

// maxHandshaking bounds the goroutines that run handshakes at once. It is a hard cap above the
// pre-authentication limits (handshake §11): up to MaxPreAuthTotal handshakes are in flight before
// the puzzle gets harder, and a carrier beyond the cap is closed without a byte.
const maxHandshaking = 4 * session.MaxPreAuthTotal

// acceptLoop takes carriers from one listener and hands each to its own goroutine, which runs the
// handshake and turns it into a table entry and a service loop. The loop itself only accepts, so
// one slow initiator never holds up the others and the limits and the puzzle policy of Limits see
// the handshakes that are really in flight (T3.5). Refusals are ordinary protocol behaviour (a
// hidden node closes silently, an expired card gets REJECT), so they are not runtime errors.
func (r *Runtime) acceptLoop(ctx context.Context, l carrier.Listener) {
	defer r.wg.Done()
	for ctx.Err() == nil {
		c, err := l.Accept(ctx)
		if err != nil {
			if ctx.Err() == nil {
				r.listenerStopped(err)
			}
			return
		}
		select {
		case r.hsSem <- struct{}{}:
		default:
			// Over the hard cap: nothing is read or sent.
			r.logIncomingRefusal(nil, IncomingRateLimit)
			_ = c.Close()
			continue
		}
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			defer func() { <-r.hsSem }()
			r.serveCarrier(ctx, c)
		}()
	}
}

// serveCarrier runs the handshake of one accepted carrier and enters the session.
func (r *Runtime) serveCarrier(ctx context.Context, c mux.Carrier) {
	r.serveCarrierAs(ctx, c, mux.PathDirect, netip.AddrPort{})
}

// serveCarrierAs is serveCarrier for a carrier of the given kind: a relay circuit answered for INCOMING
// is PathRelay, and peerAddr is the PEER_ADDR R sent with it (maybe invalid).
func (r *Runtime) serveCarrierAs(ctx context.Context, c mux.Carrier, kind mux.PathKind, peerAddr netip.AddrPort) {
	local, err := r.mainLocal(ctx)
	if err != nil {
		_ = c.Close()
		if ctx.Err() == nil {
			r.listenerStopped(err)
		}
		return
	}
	onEstablished, onPathFailed := r.pathHooks()
	hidden := r.Self().Visibility != cards.Visible
	cfg := session.AcceptConfig{
		Local:              local,
		Hidden:             hidden,
		Passes:             r.cfg.Passes,
		Puzzle:             r.cfg.Puzzle,
		Limits:             r.limits,
		Bindings:           r.bindings,
		Control:            r.control,
		Clock:              r.carrierClock,
		Kind:               kind,
		AdmitVersion:       r.admitVersion(),
		Revoked:            r.revokedList,
		Policy:             r.policyFunc,
		Verifier:           nil,
		Binder:             r.binder,
		LowPower:           r.cfg.Profile.LowPower,
		DatagramQueueBytes: r.cfg.Profile.DatagramQueueBytes(),
		IdlePadding:        r.cfg.ShapeProfile,
		OnEstablished:      onEstablished,
		OnPathFailed:       onPathFailed,
		OnBound: func(s *mux.Session) {
			r.relayc.notePeerAddr(s, peerAddr, relayOf(c)) // a circuit that only adds a path brings PEER_ADDR too
		},
	}
	est, err := session.AcceptCarrier(ctx, c, cfg)
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return
	case errors.Is(err, session.ErrPathBound):
		return
	default:
		r.logIncomingRefusal(err, IncomingRefusalClass(err, hidden))
		return
	}
	if peerAddr.IsValid() {
		r.relayc.notePeerAddr(est.Session, peerAddr, relayOf(c))
	}

	if est.Access == nil || r.accessMgr == nil {
		r.takeAccepted(ctx, local, est, nil, nil)
		return
	}
	// A hidden node books the pass (redeem or renew) before the session enters the table. A pass
	// that cannot be booked is not kept: fail closed. The bookings are bounded by admitSem.
	if r.Background() == BackgroundSuspended {
		// A pass is not spent while suspended: the peer is told to come back later.
		r.logIncomingRefusal(nil, IncomingPolicy)
		_ = est.GoAway(ctx, frame.CodeGoingAway, "background-suspended", r.cfg.RetryAfter)
		return
	}
	select {
	case r.admitSem <- struct{}{}:
	case <-ctx.Done():
		_ = est.Session.Close()
		return
	}
	defer func() { <-r.admitSem }()
	adm, card, err := r.admit(ctx, est)
	if err != nil {
		r.logIncomingRefusal(err, IncomingAccess)
		_ = est.Session.Close()
		return
	}
	r.takeAccepted(ctx, local, est, &adm, card)
	if err := r.RefreshAccess(ctx); err != nil {
		// The pass is booked and the session is valid; a failed listener refresh must not drop
		// it. The next RefreshAccess retries from the same persistent state.
		r.log.Warn("node: access refresh after a session", "err", err)
	}
}

// takeAccepted enters an accepted (and, on a hidden node, already admitted) session into the
// table and starts serving it. adm is non-nil for a session booked with a pass; such a session
// receives card, the peer card of the contact (handshake.md section 5).
func (r *Runtime) takeAccepted(ctx context.Context, local session.LocalIdentity, est *session.Established, adm *admission, card []byte) {
	if adm != nil {
		r.markAdmitted(est, *adm)
	}
	if f := beforeAdd.Load(); f != nil {
		(*f)(est)
	}
	r.dropDeadSessions(local, est)
	kept, err := r.table.Add(local, est)
	if err != nil {
		r.forgetAdmitted(est)
		_ = est.Session.Close()
		r.log.Warn("node: session table rejected an accepted session", "err", err)
		return
	}
	if kept != est {
		// Add drains the loser by the duplicate rule of wire.md section 7.3.
		r.forgetAdmitted(est)
		return
	}
	if r.Background() == BackgroundSuspended {
		// suspended closes sessions with GOAWAY (platforms.md section 2); a peer that dialed us
		// during the suspension is told to come back later, and the refusal is journalled by
		// class like the branch before admit.
		r.logIncomingRefusal(nil, IncomingPolicy)
		r.forgetAdmitted(est)
		_ = kept.GoAway(ctx, frame.CodeGoingAway, "background-suspended", r.cfg.RetryAfter)
		return
	}
	if adm != nil && len(card) > 0 {
		if err := est.PushCard(card); err != nil && !errors.Is(err, mux.ErrFeatureNotSelected) {
			// The peer card also travels in P2 on later sessions; a push failure is not fatal.
			r.log.Debug("node: access peer card push failed", "err", err)
		}
	}
	r.noteFirstSession()
	r.ensureServing(kept)
	r.relayc.sessionReady(kept.Session)
}

// dropDeadSessions takes out a session of the same peer that has no path left before the peer's new
// one is added. The peer dialed again, so it gave the old one up (it restarted, or lost the network);
// without this the duplicate rule of wire.md section 7.3 may keep the dead one for the whole grace
// of a repair, and the peer is not heard meanwhile. It is the step of NET-REDIAL-1
// (session-redial.md) when the other end redials; nothing on the wire changes.
func (r *Runtime) dropDeadSessions(local session.LocalIdentity, est *session.Established) {
	if r.table == nil || est.Peer == nil || local.Device == nil {
		return
	}
	for _, old := range r.table.Sessions() {
		if old == nil || old == est || old.Session == nil || old.Peer == nil || old.Local.Device == nil ||
			old.Peer.DeviceID != est.Peer.DeviceID || old.Local.Device.ID() != local.Device.ID() || !liveSession(old) {
			continue
		}
		if _, _, ok := old.Session.Paths(); !ok {
			r.table.Discard(old, "replaced by the peer")
		}
	}
}

// ensureServing starts exactly one service loop and one datagram pump per live session. A
// session can be reached both by dialing and by accepting, so the guard is per *mux.Session.
func (r *Runtime) ensureServing(est *session.Established) {
	if est == nil || est.Session == nil {
		return
	}
	if _, loaded := r.serving.LoadOrStore(est.Session, struct{}{}); loaded {
		return
	}
	if f := beforeServe.Load(); f != nil {
		(*f)(0)
	}
	if !r.track() {
		// The runtime has stopped: nothing is served any more, and a late counted goroutine would race
		// with the wait in Stop.
		r.serving.Delete(est.Session)
		return
	}
	go func() {
		defer r.wg.Done()
		defer r.serving.Delete(est.Session)
		if f := beforeServe.Load(); f != nil {
			(*f)(1)
		}
		defer r.forgetAdmitted(est)
		r.onPassSession(est)
		peer := r.peerOf(est)
		r.noteSession(est, peer.Card)
		r.notePeerSession(peer, est.Remote)
		r.wg.Add(1)
		go r.greaseLoop(est.Session)
		go r.datagramPump(est, peer)
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			r.pex.Run(r.ctx, est.Session, r.cfg.Profile.LowPower)
		}()
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			r.replayGrant(est.Session)
			r.sendPassGrant(r.ctx, est)
		}()
		r.chatSessionUp(peer, est.Role == session.RoleInitiator && est.Peer != nil && est.Peer.Flags&objects.FlagRelay != 0)
		if f := r.sessionUp.Load(); f != nil && r.track() {
			go func() {
				defer r.wg.Done()
				(*f)(peer.Node)
			}()
		}
		if r.track() {
			go func() {
				defer r.wg.Done()
				select {
				case <-est.Session.Done():
					r.forgetRelayNode(est)
				case <-r.ctx.Done():
				}
			}()
		}
		r.serveSession(est, peer)
	}()
}

// notePeerSession records a working session in the pex candidate table: the device becomes tried,
// and the 24-hour PEX confirmation is refreshed when the session used an address of its card.
func (r *Runtime) notePeerSession(p Peer, remote netip.AddrPort) {
	if r.peers == nil || p.Card == nil {
		return
	}
	r.peers.NoteSession(p.Card, remote, r.clock.Now())
}

// ownPublicCard returns the node's current public card, verified against the corrected clock, or
// nil when the node has no public card (D37).
func (r *Runtime) ownPublicCard(now time.Time) *objects.Card {
	ic, err := r.cfg.Cards.Current(context.Background(), objects.ScopePublic)
	if err != nil {
		return nil
	}
	c, err := objects.VerifyCard(ic.Envelope, now)
	if err != nil {
		return nil
	}
	return c
}

// serveSession dispatches incoming service streams of one session to the modules.
func (r *Runtime) serveSession(est *session.Established, peer Peer) {
	for {
		st, err := est.Session.AcceptStream(r.ctx)
		if err != nil {
			return
		}
		go r.dispatch(st, peer)
	}
}

// dispatch maps one stream to its service handler. A pair that was not selected, or that this
// side does not serve, gets UNSUPPORTED and a normal FIN (wire.md §6.3); it is never abuse.
func (r *Runtime) dispatch(st *mux.Stream, peer Peer) {
	o := st.Open()
	var h Handler
	if st.Selected() {
		h = r.handlerFor(o.Service, o.Version)
	}
	if h == nil {
		_ = st.WriteFrame(frame.TypeUnsupported, 0, frame.Unsupported{Service: o.Service}.Append(nil))
		_ = st.Close()
		return
	}
	defer func() {
		if rec := recover(); rec != nil {
			// A service bug must not take the whole node down; the stream is closed with the
			// internal code and the other sessions keep running.
			r.log.Error("node: service handler panicked", "service", o.Service, "recover", rec)
			_ = st.CloseWithCode(frame.CodeInternal, "")
		}
	}()
	h(r.ctx, peer, st)
}

// peerOf builds the authenticated view of the session. The card was verified by the handshake;
// it is verified once more against the corrected clock so services get the parsed object without
// trusting the handshake struct.
func (r *Runtime) peerOf(est *session.Established) Peer {
	p := Peer{
		SID:    est.SID,
		Path:   est.Kind,
		Remote: est.Remote,
		Local:  est.Local,
	}
	if est.Peer == nil {
		return p
	}
	p.Node = NodeID(est.Peer.NodeID)
	p.Device = DeviceID(est.Peer.DeviceID)
	card, err := objects.VerifyCard(est.Peer.Raw, r.carrierClock.Now())
	if err != nil {
		r.log.Warn("node: peer card no longer verifies", "device", p.Device.String()[:8], "err", err)
		return p
	}
	p.Card = card
	return p
}
