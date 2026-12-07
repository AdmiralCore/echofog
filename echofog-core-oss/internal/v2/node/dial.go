package node

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/clock"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/routepolicy"
	"github.com/echofog/echofog-core/internal/v2/service"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// dialFlightTerm is the longest a dial of a session runs, with its way through the relays.
const dialFlightTerm = 2 * time.Minute

// Session returns a live session to the peer device, dialing it when the table has none. opt
// carries the peer card (when the caller already has one), an alternate local identity or a
// one-shot carrier for tests and relay circuits.
func (r *Runtime) Session(ctx context.Context, peer DeviceID, opt DialOpt) (Peer, *mux.Session, error) {
	est, p, err := r.established(ctx, peer, opt)
	if err != nil {
		return Peer{}, nil, err
	}
	return p, est.Session, nil
}

// Open returns a stream of the selected version of a service (service.Open). It dials the peer
// when needed and starts serving the session in both directions.
func (r *Runtime) Open(ctx context.Context, peer DeviceID, svc uint64, opt DialOpt) (Peer, *mux.Stream, error) {
	redialed := false
	var stale *session.Established // the session that had no live path: it stays until the redial succeeds
	for try := 0; ; try++ {
		est, p, err := r.establishedReplacing(ctx, peer, opt, stale)
		if err != nil {
			return Peer{}, nil, err
		}
		pol := r.services.Policy(toChoices(est.Services))
		openSvc := r.openSvc
		if openSvc == nil {
			openSvc = service.Open
		}
		st, err := openSvc(ctx, est.Session, pol, svc)
		if err == nil {
			return p, st, nil
		}
		// The table may have handed us a session that the duplicate rule or the idle sweeper
		// is draining (T3.2 risk 1). One retry redials through Table.Get, which drops an
		// unusable session.
		if try == 0 && (errors.Is(err, mux.ErrGoingAway) || errors.Is(err, mux.ErrSessionClosed) || errors.Is(err, mux.ErrPathFailed)) {
			continue
		}
		// A session that lost every path stays in the table for the grace period (NoPathGrace) while a repair may
		// attach a new one. A caller that needs a stream now redials once instead of being told "no live path"
		// (docs/protocol/v2/session-redial.md).
		if !redialed && errors.Is(err, mux.ErrNoPath) && r.redialWorthwhile(est, peer) {
			redialed, stale = true, est
			continue
		}
		return Peer{}, nil, fmt.Errorf("node: open service %d: %w", svc, err)
	}
}

func (r *Runtime) established(ctx context.Context, peer DeviceID, opt DialOpt) (*session.Established, Peer, error) {
	return r.establishedReplacing(ctx, peer, opt, nil)
}

// establishedReplacing is established for an Open that found stale without a live path: stale is not taken as the live session and
// stays in the table until a new one is up (Table.GetReplacing). A one-shot carrier in opt that an earlier dial of the same call
// consumed cannot be used again: the redial then fails with the dial's own error.
func (r *Runtime) establishedReplacing(ctx context.Context, peer DeviceID, opt DialOpt, stale *session.Established) (*session.Established, Peer, error) {
	if !r.running() {
		return nil, Peer{}, ErrClosed
	}
	if r.Background() == BackgroundSuspended {
		return nil, Peer{}, ErrBackground
	}
	if ctx == nil {
		ctx = context.Background()
	}
	card := opt.Card
	if card == nil {
		// A module may answer on a session the runtime already has, for example the echo
		// service replying to a datagram of the peer that just sent it. The card is only
		// needed to dial a new session, so reuse a live main-identity session first.
		if est := r.liveMainSessionExcept(peer, stale); est != nil {
			r.ensureServing(est)
			return est, r.peerOf(est), nil
		}
		card = r.cardBook.Latest([32]byte(peer))
		if card == nil {
			return nil, Peer{}, fmt.Errorf("%w: %s", ErrNoPeerCard, peer)
		}
	}
	if card.DeviceID != [32]byte(peer) {
		return nil, Peer{}, fmt.Errorf("%w: card signer %x, want %s", ErrPeerCard, card.DeviceID, peer)
	}

	local, err := r.dialIdentity(ctx, opt)
	if err != nil {
		return nil, Peer{}, err
	}
	if opt.Local == nil && len(local.AccessSecret) == 0 {
		// The secret the device gave this node wins over any address: through a relay it is reached
		// by the rendezvous ID of it only (drafts/reach-card.md §5).
		local.AccessSecret, opt.space, opt.sharedSecret = r.dialSecret([32]byte(peer))
	}
	table := r.table
	if table == nil {
		return nil, Peer{}, ErrClosed
	}
	est, err := table.GetReplacing(ctx, local, [32]byte(peer), stale, func(ctx context.Context, extra ...session.DialOption) (*session.Established, error) {
		// Every caller of the peer waits for the dial that runs: it ends, whatever term its own caller has.
		ctx, cancel := context.WithTimeout(ctx, cmp.Or(r.dialTerm, dialFlightTerm))
		defer cancel()
		// The user opened the link of this node: the grant given on this session accepts it. It is
		// noted before the session enters the table, as a dial by the way of a space is.
		byLink := opt.Explicit && opt.Local == nil && len(opt.AccessSecret) > 0 && card.Scope == objects.ScopeInvite
		note := func(est *session.Established, err error) {
			if err != nil || est == nil || est.Session == nil {
				return
			}
			if byLink {
				r.reach.mark(r.reach.byLink, est.Session)
			}
			if opt.space {
				r.markSpace(est.Session)
			}
		}
		if opt.space {
			r.trimSpaceSessions()
		}
		if opt.Timers != (mux.Timers{}) {
			extra = append(extra, session.WithTimers(opt.Timers))
		}
		if r.onlyByRelay(card, opt) {
			if opt.relayHop {
				return nil, ErrRelayRequired
			}
			est, err := r.dialViaRelay(ctx, card, local, opt, extra)
			if err != nil && ctx.Err() == nil {
				err = fmt.Errorf("%w: %w", ErrRelayRequired, err)
			}
			note(est, err)
			return est, err
		}
		if opt.ViaRelay && opt.Carrier == nil && opt.CarrierFunc == nil {
			est, err := r.dialViaRelay(ctx, card, local, opt, extra)
			note(est, err)
			return est, err
		}
		est, err := r.dial(ctx, card, local, opt, extra)
		if err != nil && ctx.Err() == nil && relayFallback(err, opt) {
			viaRelay, rerr := r.dialViaRelay(ctx, card, local, opt, extra)
			note(viaRelay, rerr)
			if rerr == nil {
				return viaRelay, nil
			}
			if errors.Is(rerr, ErrNoDomesticEntry) || errors.Is(rerr, ErrRouteUnsupported) {
				return nil, rerr
			}
			err = throughRelayToo(err, rerr)
		}
		if err == nil && opt.Carrier == nil && opt.CarrierFunc == nil && opt.CarrierCard == nil {
			_, dest, dec := r.cardRoute(card)
			r.noteRoute(card.DeviceID, dec, dest, false)
		}
		note(est, err)
		return est, err
	})
	if err != nil {
		return nil, Peer{}, err
	}
	r.noteFirstSession()
	if opt.EntryNode {
		r.noteEntrySession(est.SID)
	}
	r.rememberCard(est, card, opt.Explicit)
	r.rememberEntryDial(est, opt)
	r.keepAnchorCard(est, card)
	r.bindInitiatorKey(est, card)
	r.ensureServing(est)
	return est, r.peerOf(est), nil
}

// onlyByRelay says that a new connection of this dial may only go through a relay: the route is relay-only and the
// dial is not one of a node this one works through. Every new session passes here. What the node dials for decides
// it, never what the card says of its owner; a contact is a contact whatever the purpose. Behind a proxy (where calls are
// relayed anyway) a dial goes out through it and shows no address, as before.
func (r *Runtime) onlyByRelay(card *objects.Card, opt DialOpt) bool {
	if r.CallRoute() != route.Relay || r.egress != nil || opt.Carrier != nil || opt.CarrierFunc != nil || opt.CarrierCard != nil {
		return false
	}
	if r.cfg.ChatContacts != nil && slices.Contains(r.cfg.ChatContacts(), card.NodeID) {
		return true
	}
	// a relay to go through, a node its own DHT found, an entry node, a dial under a throwaway identity (an exit), a
	// mail server of its own
	return !opt.relayHop && !opt.dhtNode && !opt.EntryNode && !opt.ListEntry && opt.Local == nil && !r.ownMailServer(card.DeviceID)
}

// namedAddressBarred says that an address the other side named (its anchors) is not to be dialed: the route is
// relay-only and nothing hides this node's address.
// NamedAddressBarred says that an address named by someone else is not dialed directly now: the route is relay only
// and no proxy hides this node.
func (r *Runtime) NamedAddressBarred() bool { return r.namedAddressBarred() }

func (r *Runtime) namedAddressBarred() bool { return r.RelayOnlyChosen() && r.egress == nil }

// RelayOnlyChosen says that the user connects through relays only. Behind a proxy the call route is relay whatever was
// chosen (SetCallRoute), so this is not CallRoute. Nothing of the LAN feature runs while it holds, proxy or not; a
// dial of a named address is barred by it where there is no proxy to take the dial.
func (r *Runtime) RelayOnlyChosen() bool { return r.relayChosen.Load() }

// ownMailServer says that the device is one this node was set to keep or hand over its mail at.
func (r *Runtime) ownMailServer(device [32]byte) bool {
	for _, list := range []func() [][32]byte{r.cfg.MailboxRelays, r.cfg.MailboxVia} {
		if list != nil && slices.Contains(list(), device) {
			return true
		}
	}
	return false
}

// dialIdentity returns the local identity of the handshake: the main one, or the one supplied by
// the caller (a throwaway identity for XX to a bare address, an identity for one exit).
func (r *Runtime) dialIdentity(ctx context.Context, opt DialOpt) (session.LocalIdentity, error) {
	local := session.LocalIdentity{}
	if opt.Local != nil {
		local = *opt.Local
		local.Features = r.withoutBirthday(local.Features)
	} else {
		var err error
		local, err = r.mainLocal(ctx)
		if err != nil {
			return session.LocalIdentity{}, err
		}
	}
	if len(opt.AccessSecret) > 0 {
		local.AccessSecret = append([]byte(nil), opt.AccessSecret...)
	}
	return local, nil
}

// hasDirectAttempt says whether a plan holds an attempt that dials an address (not only the relay).
func hasDirectAttempt(attempts []carrier.Attempt) bool {
	for _, a := range attempts {
		if a.Kind == carrier.AttemptCarrier && a.Addr != nil {
			return true
		}
	}
	return false
}

// dial runs one session.Dial with the runtime's clock, bindings, policy and carrier plan. The
// plan is raced with happy eyeballs (carrier.Dial); the first carrier is handed to session.Dial,
// and a suite retry after REJECT{suite} dials the plan again on a fresh carrier.
func (r *Runtime) dial(ctx context.Context, card *objects.Card, local session.LocalIdentity, opt DialOpt, extra []session.DialOption) (*session.Established, error) {
	if card != nil && r.cardBook.Revoked(card.NodeID, card.DeviceID) {
		return nil, session.ErrDeviceRevoked
	}
	// a failure counts against a pair only while the network the dial began on is still there
	epoch := r.policy.Epoch()
	if r.onDirectDial != nil && card != nil && opt.Carrier == nil && opt.CarrierFunc == nil {
		r.onDirectDial(card)
	}
	attempts := opt.Attempts
	// A bootstrap dial has no card: the carrier gets a shell that holds only the masking key of
	// the list, and the handshake runs XX (T5.5).
	carrierCard := card
	if opt.CarrierCard != nil {
		carrierCard, card = opt.CarrierCard, nil
	}
	if len(attempts) == 0 && card != nil {
		attempts = carrier.Plan(card, r.planInfoFor(opt.Explicit))
	}
	if r.egress != nil {
		// Behind a proxy only the TCP suites can go out (T11.6a); with none left the dial fails.
		attempts = tcpOnly(attempts)
	}
	// The country policy (T6.4) drops the attempts the network class forbids. A relay circuit, an
	// injected carrier is not a direct dial to a card address. A bootstrap dial is one, to the address
	// of the list: it has no card, but the row for that address applies all the same (L6).
	var probeBudget int
	if (card != nil || opt.CarrierCard != nil) && opt.Carrier == nil && opt.CarrierFunc == nil && !opt.Explicit {
		var perr error
		attempts, probeBudget, perr = r.applyRoutePolicy(card, attempts, opt.Probe)
		if perr != nil {
			return nil, perr
		}
	}
	if len(attempts) == 0 {
		if card == nil {
			return nil, ErrNoRoute
		}
		return nil, fmt.Errorf("%w: %s", ErrNoRoute, DeviceID(card.DeviceID))
	}

	// D21 left no direct suite only because of the border (an explicit noise3 link, a domestic-only card): a named
	// local refusal and nothing is sent; the error still wraps ErrNeedRelay, so the relay stays the fallback
	// (JOIN-POLICY-1, draft join-policy.md §1).
	if card != nil && len(opt.Attempts) == 0 && opt.Carrier == nil && opt.CarrierFunc == nil && !hasDirectAttempt(attempts) {
		if rerr := carrier.Refusal(card, r.planInfoFor(opt.Explicit)); errors.Is(rerr, carrier.ErrBorderNoCamouflage) {
			r.log.Warn("node: the card has no camouflaged suite for a link across a border; nothing was sent", "class", FailBorder)
			return nil, fmt.Errorf("%w: %w", errCarrierDial, rerr)
		}
	}

	req := carrier.DialRequest{Card: carrierCard, DialContext: r.watchedDialContext(r.cfg.DialContext),
		Narrow: r.narrow, NetworkID: r.NetworkID}
	if r.cfg.DialContext == nil {
		req.DialMSS = r.watchedDialMSS() // a direct socket can take a limited MSS; a proxy's cannot
	}
	req.SplitHello = routepolicy.SplitHello(r.cfg.HelloSplit, r.frozen())
	if probeBudget > 0 {
		req.DialContext = r.probeDialContext(probeBudget)
		req.DialMSS = nil
	}
	if opt.lanLink && probeBudget == 0 && r.cfg.Profile.BindLAN != nil {
		req.DialContext = (&net.Dialer{Control: r.lanControl()}).DialContext
		req.DialMSS = nil
	}
	dialCfg := carrier.DialConfig{Registry: r.registry, Clock: r.carrierClock, Narrow: r.narrow, NetworkID: r.NetworkID, UDP: r.udpBlock,
		Life: r.ctx}
	// The working-suite memory is a heuristic of automatic dials: a record the user named keeps
	// the order it was given (SURV-2).
	if !opt.Explicit {
		dialCfg.Memory = r.memory
	}

	var reserved []session.Pair
	var chosenPair session.Pair
	havePair := false

	// A dial of a dial run (the keeper's pass) takes its share of each pair; tried are the pairs a
	// handshake failed on.
	run := r.dialRunOf(ctx)
	var taken, tried []session.Pair
	defer func() {
		// a dial the network changed under spends nothing of the run's share
		if r.policy.Epoch() != epoch {
			tried = nil
		}
		run.settle(taken, tried)
	}()

	attempt := firstAttempt(attempts)
	var first mux.Carrier
	var entryPause time.Duration // set for a listed entry while the node never had a session
	switch {
	case opt.Carrier != nil:
		first = opt.Carrier
	case opt.CarrierFunc != nil:
		// The factory is called by session.Dial itself. An injected carrier is not counted by
		// the H11 policy: it is not a TLS dial to the card's address.
	default:
		var rerr error
		if opt.ownAnchor {
			r.holdAnchorPairs(attempts) // before the reservation: a long window open already must end
		}
		if opt.ListEntry {
			entryPause = r.holdFirstEntry(attempts)
		}
		if attempts, taken, rerr = run.admit(attempts); rerr != nil {
			return nil, rerr
		}
		attempts, reserved, rerr = r.reserveAttempts(attempts)
		if rerr != nil {
			return nil, rerr
		}
		attempt = firstAttempt(attempts)
		c, chosen, err := carrier.Dial(ctx, req, attempts, dialCfg)
		if err != nil {
			tried = reserved
			if ctx.Err() != nil || opt.repair {
				r.releaseReservations(reserved)
			} else {
				r.failReservations(ctx, reserved, epoch)
				r.noteEntryRetry(entryPause, fmt.Errorf("%w: %w", errCarrierDial, err))
			}
			r.maybeClockCheck()
			return nil, fmt.Errorf("%w: %w", errCarrierDial, err)
		}
		first, attempt = c, chosen
		chosenPair = pairOfAttempt(chosen)
		havePair = true
		r.settleReservations(reserved, chosenPair)
	}

	provided := opt.Carrier
	fn := opt.CarrierFunc
	var once sync.Once
	carrierFn := func(ctx context.Context) (mux.Carrier, error) {
		switch {
		case provided != nil:
			var c mux.Carrier
			once.Do(func() { c, provided = provided, nil })
			if c != nil {
				return c, nil
			}
			return nil, fmt.Errorf("%w: no carrier left for a suite retry", session.ErrConfig)
		case fn != nil:
			return fn(ctx)
		}
		var c mux.Carrier
		once.Do(func() { c, first = first, nil })
		if c != nil {
			return c, nil
		}
		// The one suite retry stays on the chosen address/pair (H11): it is a fresh carrier for
		// the same handshake, not a new route.
		c, _, err := carrier.Dial(ctx, req, []carrier.Attempt{attempt}, dialCfg)
		return c, err
	}

	opts := make([]session.DialOption, 0, len(extra)+8)
	onEstablished, onPathFailed := r.pathHooks()
	opts = append(opts,
		session.WithClock(r.carrierClock),
		session.WithBindings(r.bindings),
		session.WithPolicy(r.policyFunc),
		session.WithCarrierFunc(carrierFn),
		session.WithPathKind(opt.PathKind),
		session.WithLowPower(r.cfg.Profile.LowPower),
		session.WithDatagramQueueBytes(r.cfg.Profile.DatagramQueueBytes()),
		session.WithIdlePadding(r.cfg.ShapeProfile, nil),
		session.WithOnEstablished(onEstablished),
		session.WithOnPathFailed(onPathFailed),
	)
	opts = append(opts, extra...)
	if opt.ExpectedDeviceID != nil {
		opts = append(opts, session.WithExpectedDeviceID([32]byte(*opt.ExpectedDeviceID)))
	}

	est, err := session.Dial(ctx, card, attempt, local, opts...)
	if err != nil {
		r.noteClockSkew(err)
		r.maybeClockCheck()
		if havePair {
			tried = []session.Pair{chosenPair}
			switch {
			case ctx.Err() != nil || opt.repair:
				r.policy.Abandon(chosenPair)
			case penalizeDial(err):
				r.penalizeDialed(ctx, chosenPair, epoch)
				r.noteEntryRetry(entryPause, err)
			default:
				r.policy.Release(chosenPair)
			}
		}
		return nil, err
	}
	if est.Peer != nil && r.revokedPeer(est.Peer) {
		_ = est.Session.Close()
		if havePair {
			r.policy.Release(chosenPair)
		}
		return nil, session.ErrDeviceRevoked
	}
	if havePair {
		r.policy.Succeeded(chosenPair)
		run.worked(chosenPair)
		if opt.EntryNode {
			r.noteEntryPair(chosenPair)
		}
		if !r.recordPair(est.SID, 0, chosenPair, est.Session.Done()) {
			r.policy.Release(chosenPair)
		}
	}
	if !est.Unverified {
		// The clock of an unauthenticated responder says nothing (handshake.md section 4.2).
		r.samplePeer(est)
	}
	return est, nil
}

// liveMainSession returns a live session of the main local identity to peer, without dialing.
// It lets a module answer on a session it did not open with an explicit card.
func (r *Runtime) liveMainSession(peer DeviceID) *session.Established {
	return r.liveMainSessionExcept(peer, nil)
}

// liveMainSessionExcept is liveMainSession that does not return skip (the session an Open found without a live path).
func (r *Runtime) liveMainSessionExcept(peer DeviceID, skip *session.Established) *session.Established {
	table := r.table
	if table == nil || r.cfg.Device == nil {
		return nil
	}
	local := r.cfg.Device.ID()
	for _, est := range table.Sessions() {
		if est == nil || est == skip || est.Peer == nil || est.Session == nil {
			continue
		}
		if DeviceID(est.Peer.DeviceID) != peer || est.Local.Device == nil || est.Local.Device.ID() != local {
			continue
		}
		select {
		case <-est.Session.Done():
			continue
		default:
		}
		if est.Session.GoingAway() {
			continue
		}
		return est
	}
	return nil
}

func firstAttempt(attempts []carrier.Attempt) carrier.Attempt {
	if len(attempts) == 0 {
		return carrier.Attempt{}
	}
	return attempts[0]
}

// maybeClockCheck runs the D36 check after every direct L0 attempt failed. The clock gates it to
// once per 10 minutes, and it never blocks the caller.
func (r *Runtime) maybeClockCheck() {
	if r.ctx == nil || r.ctx.Err() != nil {
		return
	}
	go func() {
		if _, err := r.clock.MaybeCheckCDN(r.ctx, true); err != nil &&
			!errors.Is(err, clock.ErrNoHTTPClient) && r.ctx.Err() == nil {
			r.log.Debug("node: clock check after a failed dial", "err", err)
		}
	}()
}

// bindInitiatorKey binds the hs key of the card this node dialed (XK) to the responder's device once the
// handshake completed: the handshake proved that the responder holds the key (objects.md §3.2: a key is bound
// when a handshake completes with it). Without it the initiator side of a contact added by link never has the
// key bound, and the nearby-contacts feature, which needs both ends bound (auto-lan.md §2), would never see it.
// A conflict is the binding table's business (it reports abuse); nothing here changes the session.
func (r *Runtime) bindInitiatorKey(est *session.Established, card *objects.Card) {
	if est == nil || card == nil || est.Role != session.RoleInitiator || len(card.HsKey) <= 1 || r.bindings == nil {
		return
	}
	if est.Peer == nil || est.Peer.DeviceID != card.DeviceID {
		return
	}
	_ = r.bindings.Bind(card.HsKey.Key(), card.DeviceID)
}

// redialGap is the least time between two redials of one peer by Open (Config.RedialGap overrides it).
const redialGap = 5 * time.Second

// maxRedialPeers bounds the table of last redials.
const maxRedialPeers = 256

// redialAllowed says whether Open may redial the peer now, and notes the redial when it may. The table holds a peer ID and
// a time only, at most maxRedialPeers (the oldest is dropped).
func (r *Runtime) redialAllowed(peer DeviceID) bool {
	gap := r.cfg.RedialGap
	if gap <= 0 {
		gap = redialGap
	}
	now := r.carrierClock.Now()
	r.redialMu.Lock()
	defer r.redialMu.Unlock()
	if last, ok := r.redialAt[peer]; ok && now.Sub(last) < gap {
		return false
	}
	if r.redialAt == nil {
		r.redialAt = map[DeviceID]time.Time{}
	}
	if _, ok := r.redialAt[peer]; !ok && len(r.redialAt) >= maxRedialPeers {
		var oldest DeviceID
		var oldestAt time.Time
		first := true
		for k, v := range r.redialAt {
			if first || v.Before(oldestAt) {
				oldest, oldestAt, first = k, v, false
			}
		}
		delete(r.redialAt, oldest)
	}
	r.redialAt[peer] = now
	return true
}

// redialWorthwhile is the decision of Open after ErrNoPath: the session really has no live path and the peer's redial gap allows a
// redial. It only decides; the session stays where it is until the new one is up (Table.GetReplacing).
func (r *Runtime) redialWorthwhile(est *session.Established, peer DeviceID) bool {
	if est == nil || est.Session == nil || r.table == nil {
		return false
	}
	if _, _, live := est.Session.Paths(); live {
		return false // a path came back (a repair): the error was a moment's, not the session's
	}
	return r.redialAllowed(peer)
}
