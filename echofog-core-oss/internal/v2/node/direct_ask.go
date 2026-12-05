package node

// Asking for the exchange of addresses on a session that is already up (services.md §6.4 step 1). A
// session may have been opened without it: by a link, before the other side accepted this one, by
// the way of a space, or by the peer. The addresses come with a circuit, so one more is opened by
// the pass the peer gave this node alone, bound to the session as a path, and abandoned again.
// Nothing here is new on the wire: the peer answers it as any circuit on that pass.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/relay"
	"github.com/echofog/echofog-core/internal/v2/session"
)

const (
	// directAskGap is the least time between two such circuits to one peer.
	directAskGap = time.Minute
	// directAskTerm is the longest one of them is waited for.
	directAskTerm = 20 * time.Second
	// directAskRetry is the wait before the one more try after a refusal.
	directAskRetry = 3 * time.Second
)

// AskDirect asks for the exchange of addresses with a peer whose session runs through a relay and
// has no direct path: a call with it is a reason. Either end of the session may ask. It returns at
// once.
func (r *Runtime) AskDirect(peer DeviceID) {
	if r.relayc == nil {
		return
	}
	if est := r.liveMainSession(peer); est != nil {
		r.askDirect(est)
	}
}

// askDirectIfUnknown is askDirect for a session that has brought no address yet.
func (r *Runtime) askDirectIfUnknown(est *session.Established) {
	if r.relayc == nil || est == nil || est.Session == nil || r.relayc.peerAddrFor(est.Session).IsValid() {
		return
	}
	r.askDirect(est)
}

// askDirect opens the circuit in the background, when this node may try a direct path with the peer,
// the peer may learn its address, and it has not asked it within the last minute.
func (r *Runtime) askDirect(est *session.Established) {
	if r.relayc == nil || est == nil || est.Session == nil || est.Peer == nil || est.Session.GoingAway() {
		return
	}
	select {
	case <-est.Session.Done():
		return
	default:
	}
	if est.Local.Throwaway || !est.HasFeature(frame.FeaturePathMigration) ||
		len(est.Session.PathsOfKind(mux.PathRelay)) == 0 || est.Session.Usable(mux.PathDirect) {
		return
	}
	if !r.directOwn() || !r.directContact(est.Peer.NodeID) || r.reachCut(est) {
		return
	}
	// The pass the peer gave this node alone: not the secret of a link or of a space, which others
	// hold and on which no address is exchanged (drafts/reach-card.md §5).
	secret, space, shared := r.dialSecret(est.Peer.DeviceID)
	if secret == nil || space || shared {
		return
	}
	card := r.repairCard(est.SID)
	if card == nil {
		card = r.cardBook.Latest(est.Peer.DeviceID)
	}
	if card == nil || !r.relayc.takeAsk(est.Peer.DeviceID) {
		return
	}
	if !r.track() {
		return
	}
	go func() {
		defer r.wg.Done()
		ctx, cancel := context.WithTimeout(r.ctx, directAskTerm)
		defer cancel()
		err := r.askCircuit(ctx, est, card, secret)
		// A peer hands out its pass and registers it at the relay at the same time: a refusal gets
		// one more try.
		var refused *relay.RefusedError
		if errors.As(err, &refused) && refused.Reason != relay.ReasonLimit && r.repairWait(ctx, directAskRetry) {
			err = r.askCircuit(ctx, est, card, secret)
		}
		if err != nil {
			r.log.Debug("node: a circuit for the exchange of addresses", "err", err)
		}
	}()
}

// takeAsk says whether the peer may be asked now, and counts the asking.
func (c *relayClient) takeAsk(peer [32]byte) bool {
	gap := cmp.Or(c.r.cfg.DirectAskGap, directAskGap)
	now := c.r.carrierClock.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	for p, at := range c.asked {
		if now.Sub(at) >= gap {
			delete(c.asked, p)
		}
	}
	if _, ok := c.asked[peer]; ok {
		return false
	}
	if c.asked == nil {
		c.asked = map[[32]byte]time.Time{}
	}
	c.asked[peer] = now
	c.directAsks.Add(1)
	return true
}

// askCircuit binds one more circuit that asks for the addresses to the session, as a standby path,
// and abandons it after the drain time: what it was for came with it.
func (r *Runtime) askCircuit(ctx context.Context, est *session.Established, card *objects.Card, secret []byte) error {
	route := r.relayRoute(card, secret, false)
	if len(route.hops) == 0 {
		return relay.ErrNoRelay
	}
	co := route.opt
	co.WantAddr = true
	var path uint64
	_, _, err := relay.Establish(ctx, route.hops, route.target, func(ctx context.Context, cr mux.Carrier) (*session.Established, error) {
		// The end that accepted the session notes the address before it binds: the other end offers
		// its candidates as soon as the path is there, and this one has to answer with its own.
		if est.Role == session.RoleResponder {
			r.relayc.notePeerAddr(est.Session, peerAddrOf(cr), relayOf(cr))
		}
		id, err := r.addPathTo(ctx, est, DialOpt{Carrier: cr, PathKind: mux.PathRelay}, false)
		if err != nil {
			return nil, err
		}
		path = id
		return est, nil
	}, co)
	if err != nil {
		return fmt.Errorf("node: relay circuit: %w", err)
	}
	r.retirePaths(est, []uint64{path})
	return nil
}
