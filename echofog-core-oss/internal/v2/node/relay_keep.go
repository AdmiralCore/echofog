package node

// Keeping a relayed session on a circuit. The card of a client without a listener has no address, so
// the only path to it is a circuit through its relay, and a circuit ends: the relay restarts, either
// end loses its line to the relay, or the circuit carries the relay's limit (4 GiB by default). The
// session outlives it: the end that dialed opens a new circuit and binds it to the same session with
// PATH_BIND (services.md §6.2, wire.md §8.3), after a loss and ahead of the limit. Nothing here is
// new on the wire.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/punch"
	"github.com/echofog/echofog-core/internal/v2/relay"
	"github.com/echofog/echofog-core/internal/v2/session"
)

const (
	// relayRenewAt is what a circuit may carry, both ways together as the relay counts it, before
	// it is replaced: seven eighths of the relay's default limit. The rest, 512 MiB, lasts over a
	// minute at the relay's full default rate. A relay with a lower limit ends the circuit first,
	// and the loss is repaired like any other.
	relayRenewAt = relay.DefaultPerCircuit / 8 * 7
	// relayRenewDrain is how long the replaced circuit stays, for what is still on it, before it is
	// abandoned. A relay lets a pair of nodes hold two circuits, so the old one must go before the
	// next replacement.
	relayRenewDrain = 5 * time.Second
	// relayRenewPoll is how often the bytes of a circuit are looked at.
	relayRenewPoll = 500 * time.Millisecond
)

// errRelayBind: a circuit to the peer was made, and the session could not be bound to it: the peer
// no longer holds the session.
var errRelayBind = errors.New("node: the new relay circuit did not take the session")

// rememberRelayDial keeps the secret a relayed session was dialed with until the session ends: a
// later circuit to a peer without a listener is asked for by the same rendezvous ID when the peer
// has given no secret of its own since.
func (c *relayClient) rememberRelayDial(est *session.Established, secret []byte) {
	if len(secret) == 0 {
		return
	}
	c.mu.Lock()
	c.dialSecrets[est.SID] = append([]byte(nil), secret...)
	c.mu.Unlock()
	go func() {
		<-est.Session.Done()
		c.mu.Lock()
		delete(c.dialSecrets, est.SID)
		c.mu.Unlock()
	}()
}

// rebindRelay opens a new circuit to the peer of est and makes it the session's active path, unless a
// proven direct path carries the session: the circuit is then the way back (wire.md §8.6).
func (r *Runtime) rebindRelay(ctx context.Context, est *session.Established) error {
	card := r.repairCard(est.SID)
	if card == nil {
		card = r.cardBook.Latest(est.Peer.DeviceID)
	}
	if card == nil {
		return fmt.Errorf("%w: %s", ErrNoPeerCard, DeviceID(est.Peer.DeviceID))
	}
	route, co := r.repairRoute(est, card)
	if len(route.hops) == 0 {
		if route.keep != nil {
			return r.noEntry()
		}
		return relay.ErrNoRelay
	}
	var (
		bindErr error
		circ    *relay.Circuit
	)
	_, hop, err := relay.Establish(ctx, route.hops, route.target, func(ctx context.Context, cr mux.Carrier) (*session.Established, error) {
		circ, _ = cr.(*relay.Circuit)
		// only a direct path that carries now keeps the circuit a standby one: a failing one is no
		// path to leave the streams and the signals of a call on
		replace := !est.Session.HealthyPath(mux.PathDirect)
		if _, err := r.addPathTo(ctx, est, DialOpt{Carrier: cr, PathKind: mux.PathRelay}, replace); err != nil {
			bindErr = err
			return nil, err
		}
		return est, nil
	}, co)
	if err != nil {
		if bindErr != nil {
			return fmt.Errorf("%w: %w", errRelayBind, bindErr)
		}
		return fmt.Errorf("node: relay circuit: %w", err)
	}
	r.relayc.mu.Lock()
	r.relayc.lastRelay[est.Peer.DeviceID] = hop.Device
	r.relayc.mu.Unlock()
	r.keepCircuit(est, circ)
	r.relayc.offerDatagrams(est, circ, hop, route.target, route.opt)
	return nil
}

// repairRoute is the way a repair of the circuit of est is asked: the route to the peer of card and
// the options of CONNECT.
func (r *Runtime) repairRoute(est *session.Established, card *objects.Card) (relayRouteTo, relay.ConnectOptions) {
	// The secret a dial to the peer uses now (its own, or a space's while it is a member); before
	// there is one, the secret of the first dial, which came with a link.
	secret, space, shared := r.dialSecret(est.Peer.DeviceID)
	link := false
	if secret == nil {
		r.relayc.mu.Lock()
		secret = r.relayc.dialSecrets[est.SID]
		r.relayc.mu.Unlock()
		link = len(secret) > 0
		shared = link && card.Scope == objects.ScopeInvite
	}
	route := r.relayRoute(card, secret, space || shared)
	// the new circuit brings the addresses as they are now, by the rules of a first dial
	co := route.opt
	co.WantAddr = !space && !shared && r.directOwn() && r.mayAskAddress(card, secret, link)
	return route, co
}

// retirePaths abandons, after the drain time, the paths a new circuit replaced. The one that carries
// the session by then stays.
func (r *Runtime) retirePaths(est *session.Established, old []uint64) {
	drain := r.cfg.RelayRenewDrain
	if drain <= 0 {
		drain = relayRenewDrain
	}
	if len(old) == 0 || !r.track() {
		return
	}
	go func() {
		defer r.wg.Done()
		if !r.repairWait(r.ctx, drain) {
			return
		}
		for _, id := range old {
			ids, active, ok := est.Paths()
			if !ok || len(ids) < 2 || id == active {
				continue
			}
			if err := est.AbandonPath(id, frame.CodeNoError); err != nil && !errors.Is(err, mux.ErrNoPath) {
				r.log.Debug("node: abandoning a replaced relay path", "err", err)
			}
		}
	}()
}

// redialRelayed replaces a relayed session that cannot take another path (no path-migration): a new
// session through a new circuit. The old one stays in the table until the new one is up, so a try
// that finds the relay or the peer not back yet can be made again.
func (r *Runtime) redialRelayed(ctx context.Context, est *session.Established, opt DialOpt) error {
	if opt.Card == nil {
		opt.Card = r.repairCard(est.SID)
	}
	if secret, _, _ := r.dialSecret(est.Peer.DeviceID); secret == nil {
		// There is no secret of the peer yet: the one of the first dial names it. (With one, the
		// dial takes it, and the rules that go with it, by itself.)
		r.relayc.mu.Lock()
		opt.AccessSecret = r.relayc.dialSecrets[est.SID]
		r.relayc.mu.Unlock()
	}
	next, _, err := r.establishedReplacing(ctx, DeviceID(est.Peer.DeviceID), opt, est)
	if err != nil {
		return err
	}
	if next != est {
		r.traceCloser(est.SID, "repair")
		_ = est.Session.Close()
	}
	return nil
}

// replaceCircuit binds a new circuit and retires what carried the session before it.
func (r *Runtime) replaceCircuit(ctx context.Context, est *session.Established) error {
	old := est.Session.PathsOfKind(mux.PathRelay) // a direct path is not what a circuit replaces
	if err := r.rebindRelay(ctx, est); err != nil {
		return err
	}
	r.retirePaths(est, old)
	return nil
}

// keepCircuit watches the bytes of a circuit of a session this node dialed and replaces it before
// the relay's limit ends it. The new circuit is watched in turn.
func (r *Runtime) keepCircuit(est *session.Established, circ *relay.Circuit) {
	if circ == nil || est.Role != session.RoleInitiator || !est.HasFeature(frame.FeaturePathMigration) || !r.track() {
		return
	}
	limit := r.cfg.RelayRenewAt
	if limit == 0 {
		limit = relayRenewAt
	}
	go func() {
		defer r.wg.Done()
		for {
			if !r.repairWait(r.ctx, relayRenewPoll) {
				return
			}
			select {
			case <-est.Session.Done():
				return
			case <-circ.Done():
				return // a lost circuit is repaired by relayPathLost
			default:
			}
			if circ.Carried() < limit || est.Session.GoingAway() || r.reachCut(est) {
				continue
			}
			ctx, cancel := context.WithTimeout(r.ctx, 20*time.Second)
			err := r.replaceCircuit(ctx, est)
			cancel()
			if err == nil {
				return
			}
			r.log.Debug("node: replacing a relay circuit before its limit", "err", err)
			if !r.repairWait(r.ctx, repairBase) {
				return
			}
		}
	}()
}

// noLivePath: the session has lost every path, and none is left to recover.
func (r *Runtime) noLivePath(est *session.Established) bool {
	return len(est.Session.PathKinds()) == 0
}

// relayPathLost starts a repair when a relayed session this node dialed lost its last path. A path
// lost outright (the circuit was reset) raises no "path failing", which is what starts the repair of
// a path that only went silent.
func (r *Runtime) relayPathLost(f mux.PathFailure) {
	if f.Kind != mux.PathRelay || errors.Is(f.Cause, mux.ErrPathAbandoned) {
		return
	}
	est := r.sessionBySID(f.SID)
	if est == nil || est.Role != session.RoleInitiator || est.Kind != mux.PathRelay || est.Session.Healthy() {
		return
	}
	r.relayc.markRelayDead(est.Peer.DeviceID)
	r.startRepair(est)
}

// reachCut says the session was ended on purpose: its contact was revoked or blocked. Nothing opens
// a way to such a peer again by itself.
func (r *Runtime) reachCut(est *session.Established) bool {
	if r.accessMgr == nil {
		return false
	}
	return r.reach.marked(r.reach.cut, est.Session) || (est.Peer != nil && r.barred(est.Peer.NodeID))
}

// relayRouteTo is what a circuit to the peer of card is asked with.
type relayRouteTo struct {
	hops   []relay.Hop
	target [32]byte
	opt    relay.ConnectOptions
	keep   func(*objects.Card) bool
}

// relayRoute chooses the relays and names the target. secret is the access secret the session is
// reached with. shared says others hold it too (it came with a link, or a space published it): any
// of them could register its ID, so it is used only with CONNECT.expect through a relay that
// honours it (drafts/reach-card.md §6, W3: fail closed). A secret a node gave to this one alone is
// not shared.
func (r *Runtime) relayRoute(card *objects.Card, secret []byte, shared bool) relayRouteTo {
	own, _, dec := r.cardRoute(card)
	out := relayRouteTo{target: card.NodeID, keep: r.entryFilter(dec, own)}
	out.hops = r.relayc.hops(card.NodeID, card.DeviceID, out.keep, shared)
	if len(secret) > 0 {
		// A hidden or unlisted peer is registered under rendezvous IDs only (services.md §6.3).
		out.target, out.opt.TargetKind = punch.RendezvousID(secret, punch.Day(r.clock.Now())), relay.TargetRendezvous
		if shared {
			expect := relay.ExpectTag(out.target, card.NodeID)
			out.opt.Expect = expect[:]
		}
	}
	return out
}
