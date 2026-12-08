package node

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/punch"
	"github.com/echofog/echofog-core/internal/v2/relay"
	"github.com/echofog/echofog-core/internal/v2/service"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// PunchNetwork supplies the datagram side of hole punching for one session (T6.2): the addresses to
// offer, the junk sender on the noise3 listener's socket and the noise3 Init dialer.
type PunchNetwork interface {
	Net(peer DeviceID, role punch.Role) punch.Net
}

const (
	// maxIncomingCircuits bounds the circuit handshakes a node answers at once (INCOMING from its
	// relays): a node that a whole space writes to is reached by many in the same moment.
	maxIncomingCircuits = 32
	// maxPexRelayHops is how many relay cards from PEX (no session yet) one dial may add.
	maxPexRelayHops = 3
)

// relayClient is the client side of relay/2 in the node (T6.2, N1): choosing relays, building a
// session through a circuit, the answer side of INCOMING, and the punch engines of relayed sessions.
type relayClient struct {
	r   *Runtime
	sem chan struct{}
	// circuits asked of this node that it did not answer, by reason, since the last line of the journal
	dropped [incomingDropReasons]atomic.Uint64

	mu          sync.Mutex
	engines     map[*mux.Session]*punchState
	pendingAddr map[*mux.Session]seenPeer      // PEER_ADDR of an answered circuit until its engine exists
	early       map[*mux.Session][]frame.Frame // F1: PUNCH frames that beat the session into the table
	lastRelay   map[[32]byte][32]byte          // peer device → relay device that carried the last session
	dead        relay.DeadSet                  // relays whose circuit died lately: not chosen again for a while
	dialSecrets map[[16]byte][]byte            // session → the secret it was dialed with through a relay
	asked       map[[32]byte]time.Time         // peer device → when a circuit last asked it for its address
	directAsks  atomic.Int64                   // circuits opened for the exchange of addresses alone

	kick    chan struct{}                      // register now: a pass is new or gone
	changed chan struct{}                      // closed and replaced when held changes
	held    map[*mux.Session]map[[32]byte]bool // today's rendezvous IDs each relay session took
	shaking map[[32]byte]int                   // handshakes in flight by rendezvous ID
	// answered circuits still open on an invitation: in all, and of each caller
	live       map[access.PassID]int
	liveCaller map[circuitCaller]int
	// live circuits that came by the meeting ID of the account, by their caller
	meet  map[[32]byte]int
	meetN int
}

// punchState is what the node keeps for the punching of one relayed session.
type punchState struct {
	eng      *punch.Engine
	est      *session.Established
	peerAddr netip.AddrPort // the peer's address as its relay saw it (PEER_ADDR), maybe invalid
	relay    [32]byte       // the device of that relay; zero when unknown
	cardOnce sync.Once      // F2: the peer card is verified once per session, not per PUNCH frame
	cardIPs  []netip.Addr
	noAsk    string // why this end asked for no address when it dialed; "" when it asked or answered
}

func newRelayClient(r *Runtime) *relayClient {
	return &relayClient{r: r, sem: make(chan struct{}, maxIncomingCircuits),
		engines:     map[*mux.Session]*punchState{},
		pendingAddr: map[*mux.Session]seenPeer{},
		dialSecrets: map[[16]byte][]byte{},
		early:       map[*mux.Session][]frame.Frame{},
		lastRelay:   map[[32]byte][32]byte{},
		kick:        make(chan struct{}, 1),
		changed:     make(chan struct{}),
		held:        map[*mux.Session]map[[32]byte]bool{},
		shaking:     map[[32]byte]int{},
		live:        map[access.PassID]int{},
		liveCaller:  map[circuitCaller]int{},
		meet:        map[[32]byte]int{}}
}

// kickRegister asks the register loop to run now.
func (c *relayClient) kickRegister() {
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

// holder is the node ID of a connected relay that took the rendezvous ID.
func (c *relayClient) holder(id [32]byte) (NodeID, bool) {
	if c.r.table == nil {
		return NodeID{}, false
	}
	for _, est := range c.r.table.Sessions() {
		if est == nil || est.Peer == nil || !liveSession(est) {
			continue
		}
		c.mu.Lock()
		ok := c.held[est.Session][id]
		c.mu.Unlock()
		if ok {
			return NodeID(est.Peer.NodeID), true
		}
	}
	return NodeID{}, false
}

// holds says whether some connected relay took the rendezvous ID.
func (c *relayClient) holds(id [32]byte) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for sess, ids := range c.held {
		select {
		case <-sess.Done():
			continue
		default:
		}
		if ids[id] {
			return true
		}
	}
	return false
}

// registeredAt says whether the relay of this session took a registration of this node.
func (c *relayClient) registeredAt(sess *mux.Session) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.held[sess]) > 0
}

// registeredChanged is closed at the next change of what the relays hold.
func (c *relayClient) registeredChanged() <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.changed
}

// setHeld records what a relay session took; nil forgets the session.
func (c *relayClient) setHeld(sess *mux.Session, ids [][32]byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ids == nil {
		delete(c.held, sess)
		return
	}
	m := make(map[[32]byte]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	c.held[sess] = m
	close(c.changed)
	c.changed = make(chan struct{})
}

// circuitCaller is who holds circuits on an invitation: the node the relay names as the source of
// INCOMING. A relay names it only on a circuit whose CONNECT carries expect; the callers it does not
// name are all one.
type circuitCaller struct {
	pass   access.PassID
	source [32]byte
}

// takeCircuit counts a circuit this node is about to answer on one of its rendezvous IDs; inv is the
// pass when the ID is one of an invitation. It refuses when two handshakes on the ID are already in
// flight, when the caller holds maxCircuitsPerCaller circuits of the invitation, or when the
// invitation holds maxCircuitsPerInvite of them. shaken ends the handshake part, closed the circuit:
// it frees the place when the circuit's stream ends, with the session over it.
func (c *relayClient) takeCircuit(id [32]byte, inv *access.PassID, source []byte) (ok bool, shaken, closed func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var who circuitCaller
	if inv != nil {
		who.pass = *inv
		copy(who.source[:], source)
	}
	if c.shaking[id] >= maxShakingPerID ||
		(inv != nil && (c.liveCaller[who] >= maxCircuitsPerCaller || c.live[who.pass] >= maxCircuitsPerInvite)) {
		return false, nil, nil
	}
	c.shaking[id]++
	if inv != nil {
		c.live[who.pass]++
		c.liveCaller[who]++
	}
	var once, onceClosed sync.Once
	shaken = func() {
		once.Do(func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			freeSlot(c.shaking, id)
		})
	}
	closed = func() {
		onceClosed.Do(func() {
			if inv == nil {
				return
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			freeSlot(c.live, who.pass)
			freeSlot(c.liveCaller, who)
		})
	}
	return true, shaken, closed
}

// freeSlot takes one off a count and forgets a count that reaches zero.
func freeSlot[K comparable](m map[K]int, k K) {
	if m[k]--; m[k] <= 0 {
		delete(m, k)
	}
}

// punchEnabled: punching needs a datagram side and a profile that may send extra datagrams.
func (r *Runtime) punchEnabled() bool {
	if p, ok := r.cfg.PunchNet.(interface{ Ready() bool }); ok && !p.Ready() {
		return false
	}
	return r.cfg.PunchNet != nil && r.cfg.Profile.UDP != UDPBlocked
}

// DirectTried says whether this node attempts a direct path to the device: hole punching is on, or
// the device's card names an address to dial. Without either, a relayed link is not a failed direct
// one.
func (r *Runtime) DirectTried(peer DeviceID) bool {
	if r.punchEnabled() {
		return true
	}
	card := r.peerCard(peer)
	return card != nil && len(card.Addrs()) > 0
}

func hopOf(est *session.Established) relay.Hop {
	return relay.Hop{
		Node: est.Peer.NodeID, Device: est.Peer.DeviceID, Datagrams: hopDatagrams(est),
		Open: func(ctx context.Context) (*mux.Stream, error) {
			return est.Session.OpenStream(ctx, service.Relay, 2)
		},
	}
}

// errUnboundRelay: a relay of an older build; it would ignore CONNECT.expect.
var errUnboundRelay = errors.New("node: the relay does not bind a rendezvous to its node")

// bindsRendezvous says whether the relay at the other end of the session offered bound-rendezvous.
func bindsRendezvous(sess *mux.Session) bool {
	return sess != nil && sess.HasFeature(frame.FeatureBoundRendezvous)
}

// hops returns the relays to try to reach target, best first (relay.Choose): relays that carried the
// last session to the same peer first, then the other connected relays, then relay cards from PEX
// that have no session yet (N2; their Open dials first). With bound, only relays that offer
// bound-rendezvous.
func (c *relayClient) hops(target, targetDevice [32]byte, keep func(*objects.Card) bool, bound bool) []relay.Hop {
	r := c.r
	byNode := map[[32]byte]*session.Established{}
	var cands []relay.Candidate
	dead, avoid := c.dead.Active(r.clock.Now())
	for _, est := range r.table.Sessions() {
		if est == nil || est.Peer == nil || est.Session == nil || !liveSession(est) {
			continue
		}
		if est.Peer.NodeID == target || est.Peer.DeviceID == targetDevice {
			continue
		}
		if bound && !bindsRendezvous(est.Session) {
			continue
		}
		if keep != nil {
			card, err := objects.VerifyCard(est.Peer.Raw, r.carrierClock.Now())
			if err != nil || !keep(card) {
				continue
			}
		}
		byNode[est.Peer.NodeID] = est
		cand := relay.Candidate{Node: est.Peer.NodeID, Device: est.Peer.DeviceID,
			Flags: est.Peer.Flags, Connected: true}
		if len(avoid) > 0 {
			// only after a death: reading the networks verifies the card, on every dial otherwise
			cand.Wide = r.relayWide(est.Peer.Raw)
		}
		cands = append(cands, cand)
	}
	common := map[[32]byte]struct{}{}
	c.mu.Lock()
	if last, ok := c.lastRelay[targetDevice]; ok {
		common[last] = struct{}{}
	}
	c.mu.Unlock()
	// a relay whose circuit died lately is tried last, after the relays of its network, which come
	// after the others (RELAY-CIRCUIT-FAILOVER)
	chosen := relay.ChooseAvoid(cands, common, dead, avoid, func(n int) int { return mrand.IntN(n) })
	hops := make([]relay.Hop, 0, len(chosen)+maxPexRelayHops)
	var lastResort []relay.Hop // dead ones: after the relay cards too
	for _, cand := range chosen {
		if relay.IsDead(dead, cand.Node, cand.Device) {
			lastResort = append(lastResort, hopOf(byNode[cand.Node]))
			continue
		}
		hops = append(hops, hopOf(byNode[cand.Node]))
	}
	if r.peers != nil {
		added := 0
		for _, card := range r.peers.DialCandidates(32, r.clock.Now()) {
			if added == maxPexRelayHops {
				break
			}
			if card.Body == nil || card.Body.GetFlags()&objects.FlagRelay == 0 ||
				card.NodeID == target || card.DeviceID == targetDevice {
				continue
			}
			if keep != nil && !keep(card) {
				continue
			}
			if _, have := byNode[card.NodeID]; have {
				continue
			}
			card := card
			hops = append(hops, relay.Hop{Node: card.NodeID, Device: card.DeviceID,
				Open: func(ctx context.Context) (*mux.Stream, error) {
					_, sess, err := r.Session(ctx, DeviceID(card.DeviceID), DialOpt{Card: card, relayHop: true})
					if err != nil {
						return nil, err
					}
					if bound && !bindsRendezvous(sess) {
						return nil, errUnboundRelay
					}
					return sess.OpenStream(ctx, service.Relay, 2)
				}})
			added++
		}
	}
	return append(hops, lastResort...)
}

// relayWide returns the /16 (IPv6 /24) networks of the addresses in a relay's card; nil when the
// card does not show.
func (r *Runtime) relayWide(raw []byte) []netip.Prefix {
	card, err := objects.VerifyCard(raw, r.carrierClock.Now())
	if err != nil {
		return nil
	}
	var out []netip.Prefix
	for _, a := range card.Addrs() {
		if ip, err := netip.ParseAddr(strings.Trim(a.GetHost(), "[]")); err == nil {
			out = append(out, relay.WideOf(ip))
		}
	}
	return out
}

// markRelayDead notes that the relay that carried the session with peer lost its circuit.
func (c *relayClient) markRelayDead(peer [32]byte) {
	if c == nil {
		return
	}
	r := c.r
	c.mu.Lock()
	dev, ok := c.lastRelay[peer]
	c.mu.Unlock()
	if !ok {
		return
	}
	var node [32]byte
	var wide []netip.Prefix
	for _, est := range r.table.Sessions() {
		if est != nil && est.Peer != nil && est.Peer.DeviceID == dev {
			node, wide = est.Peer.NodeID, r.relayWide(est.Peer.Raw)
			break
		}
	}
	if node == ([32]byte{}) {
		node = dev
	}
	c.dead.Mark(node, dev, wide, r.clock.Now())
}

// anchorHops are the relays of a peer's anchors as hops: over the session this node has with one,
// or over one it opens when the hop is tried. They bind a rendezvous or are not used.
func (c *relayClient) anchorHops(anchors []objects.Anchor, keep func(*objects.Card) bool) []relay.Hop {
	r := c.r
	var out []relay.Hop
next:
	for _, a := range anchors {
		for _, est := range r.table.Sessions() {
			if est == nil || est.Peer == nil || est.Session == nil || !liveSession(est) || est.Peer.NodeID != a.Node {
				continue
			}
			if !bindsRendezvous(est.Session) {
				continue next
			}
			if keep != nil {
				card, err := objects.VerifyCard(est.Peer.Raw, r.carrierClock.Now())
				if err != nil || !keep(card) {
					continue next
				}
			}
			out = append(out, hopOf(est))
			continue next
		}
		out = append(out, relay.Hop{Node: a.Node, Open: func(ctx context.Context) (*mux.Stream, error) {
			card, err := r.anchorCard(ctx, a)
			if err != nil {
				return nil, err
			}
			if keep != nil && !keep(card) {
				return nil, relay.ErrNoRelay
			}
			_, sess, err := r.Session(ctx, DeviceID(card.DeviceID), DialOpt{Card: card, relayHop: true})
			if err != nil {
				return nil, err
			}
			if !bindsRendezvous(sess) {
				return nil, errUnboundRelay
			}
			return sess.OpenStream(ctx, service.Relay, 2)
		}})
	}
	return out
}

// anchorCard gets the card of an anchor this node has no session with: an anchors object names the
// node, its keys and its addresses, not its card. The card read at an address is taken only if it is
// that node's, with that handshake key, and says it relays.
func (r *Runtime) anchorCard(ctx context.Context, a objects.Anchor) (*objects.Card, error) {
	card, hs, targets := r.anchorWays(ctx, a)
	if card != nil {
		return card, nil
	}
	if r.namedAddressBarred() {
		return nil, ErrRelayRequired
	}
	last := relay.ErrNoRelay
	for _, t := range targets {
		var opt DialOpt
		if r.anchorDialHook != nil {
			opt = r.anchorDialHook(t)
		}
		res, err := r.DialBootstrap(ctx, t, opt)
		if err != nil {
			last = err
			continue
		}
		card := res.Card
		key := card.Body.GetHsKey()
		if card.NodeID != a.Node || len(key) != 33 || [32]byte(key[1:]) != hs || card.Body.GetFlags()&objects.FlagRelay == 0 {
			last = errNotTheAnchor
			continue
		}
		return card, nil
	}
	return nil, fmt.Errorf("node: anchor: %w", last)
}

// anchorWays is how the relay an anchor names may be reached: a card already known, or the handshake
// key to expect and where to ask for it. For a relay of a signed list nothing a link says about it
// is used: its addresses are the publisher's own and would show it who opens the link
// (SEC-REVIEW-NAMES 1). Such a relay is reached by its card in the entry list, by a card held, or by
// one the DHT has under its node ID, of the key the anchor list signs; with none it is not used.
func (r *Runtime) anchorWays(ctx context.Context, a objects.Anchor) (*objects.Card, [32]byte, []BootstrapTarget) {
	if r.cfg.ListedRelay != nil {
		if card := r.cfg.ListedRelay(a.Node); card != nil {
			return card, [32]byte{}, nil
		}
	}
	for _, s := range r.signedList().Anchors {
		if s.Node != a.Node {
			continue
		}
		if card := cardOfListed(r.cardBook.LatestCards(0), s); card != nil && card.Body.GetFlags()&objects.FlagRelay != 0 {
			return card, s.HS, nil
		}
		found, err := r.lookupAnchor(ctx, a.Node)
		if err != nil {
			r.log.Debug("node: the DHT has no card of the anchor", "err", err)
		}
		if card := cardOfListed(found, s); card != nil && card.Body.GetFlags()&objects.FlagRelay != 0 {
			if _, err := objects.VerifyCard(card.Env.Raw, r.clock.Now()); err == nil {
				return card, s.HS, nil
			}
		}
		return nil, s.HS, nil
	}
	targets := make([]BootstrapTarget, 0, len(a.Addrs))
	for _, addr := range a.Addrs {
		if addr.GetHost() != "" {
			targets = append(targets, BootstrapTarget{Addr: addr, Mask: keys.New(keys.X25519, a.MaskKey[:])})
		}
	}
	return nil, a.HS, targets
}

// errNotTheAnchor: the node at an address of an anchor is not the one the anchors object names.
var errNotTheAnchor = errors.New("node: not the anchor named")

// dialViaRelay builds the first path of a session to card's device through a relay circuit and
// starts its hole punching. The end-to-end handshake runs inside the circuit; R sees sealed
// records only.
func (r *Runtime) dialViaRelay(ctx context.Context, card *objects.Card, local session.LocalIdentity, opt DialOpt, extra []session.DialOption) (*session.Established, error) {
	c := r.relayc
	_, dest, dec := r.cardRoute(card)
	// A secret others hold too (a link's, a space's) is dialed with CONNECT.expect through a bound
	// relay only (relayRoute).
	shared := opt.space || opt.sharedSecret || len(opt.AccessSecret) > 0 && card.Scope == objects.ScopeInvite
	// The meeting secret of the peer, which all its contacts hold, names the ID instead of the pass.
	meet := len(opt.MeetSecret) > 0
	secret := local.AccessSecret
	if meet {
		secret, shared = opt.MeetSecret, true
	}
	route := r.relayRoute(card, secret, shared)
	keep, hops, target := route.keep, route.hops, route.target
	var anchors []relay.Hop
	if meet {
		anchors = c.anchorHops(opt.Anchors, keep)
		hops = slices.DeleteFunc(hops, func(h relay.Hop) bool {
			return slices.ContainsFunc(opt.Anchors, func(a objects.Anchor) bool { return a.Node == h.Node })
		})
	}
	if opt.hidden {
		theirs := func(h relay.Hop) bool { return h.Node == card.NodeID }
		anchors, hops = slices.DeleteFunc(anchors, theirs), slices.DeleteFunc(hops, theirs)
	}
	if opt.oneRelay {
		anchors = anchors[:min(len(anchors), 1)]
		hops = hops[:min(len(hops), 1-len(anchors))]
	}
	// A pass of this node alone that came a moment ago: the relay may not have its ID yet.
	fresh := !shared && r.freshPass(card.DeviceID)
	if len(anchors)+len(hops) == 0 {
		if keep != nil {
			return nil, r.noEntry()
		}
		return nil, relay.ErrNoRelay
	}
	// Whether UDP may go to this peer is decided when PEER_ADDR is known (allowed): before that
	// there is no destination to ask the country policy about. Asking for addresses depends on the
	// conditions that are this node's own (services.md §6.4).
	punching := r.punchEnabled() && !opt.hidden
	co := route.opt
	co.WantAddr = !opt.hidden && !opt.space && !opt.sharedSecret && !meet && r.directOwn() && r.mayAskAddress(card, local.AccessSecret, len(opt.AccessSecret) > 0)
	if r.onCircuit != nil {
		r.onCircuit(co.WantAddr)
	}
	var circ *relay.Circuit
	dial := func(ctx context.Context, cr mux.Carrier) (*session.Established, error) {
		circ, _ = cr.(*relay.Circuit)
		o := opt
		o.Carrier, o.CarrierFunc, o.PathKind, o.Attempts = cr, nil, mux.PathRelay, nil
		return r.dial(ctx, card, local, o, extra)
	}
	var (
		est *session.Established
		hop relay.Hop
		err error = relay.ErrNoRelay
	)
	// The anchors first: the peer is registered there.
	var atAnchor *relay.RefusedError
	if len(anchors) > 0 {
		est, hop, err = relay.Establish(ctx, anchors, target, dial, co)
		errors.As(err, &atAnchor)
	}
	if err != nil && len(hops) > 0 {
		est, err = askAgain(ctx, fresh, r.repairWait, func() (e *session.Established, err error) {
			e, hop, err = relay.Establish(ctx, hops, target, dial, co)
			return e, err
		})
	}
	if err != nil {
		if atAnchor != nil && atAnchor.Reason != relay.ReasonLimit {
			if f := r.reach.stale.Load(); f != nil {
				(*f)(NodeID(card.NodeID))
			}
			r.events.Emit(Event{Kind: EventMeetSecretStale, At: r.clock.Now(), Contact: NodeID(card.NodeID),
				Message: "a contact was not found at its anchor by its meeting secret: a fresh one may be needed"})
		}
		if ctx.Err() == nil {
			r.noteCircuitRefused(NodeID(card.NodeID), len(anchors)+len(hops), err, atAnchor)
		}
		return nil, fmt.Errorf("node: relay dial: %w", err)
	}
	r.relayFailed.noteRelayFailed(card.NodeID, "", r.clock.Now())
	c.mu.Lock()
	c.lastRelay[card.DeviceID] = hop.Device
	c.mu.Unlock()
	c.rememberRelayDial(est, opt.AccessSecret)
	r.keepCircuit(est, circ)
	c.offerDatagrams(est, circ, hop, target, route.opt)
	r.noteRoute(card.DeviceID, dec, dest, keep != nil)
	switch {
	case opt.hidden:
	case !punching:
		r.noteNoDirect(est.Peer.NodeID, r.directOwnRefusal())
	case !est.Session.HasFeature(frame.FeaturePathMigration):
		r.noteNoDirect(est.Peer.NodeID, noPathMigration)
	default:
		var pa netip.AddrPort
		if circ != nil {
			pa = circ.PeerAddr()
		}
		var via [32]byte
		if circ != nil {
			via = circ.RelayDevice()
		}
		var noAsk string
		if !co.WantAddr {
			noAsk = notAsked(opt, card, secret, shared)
		}
		c.startPunch(est, punch.Initiator, pa, via, noAsk)
	}
	return est, nil
}

// freshPassFor is how long after a pass came its holder may be ahead of its giver's relay, and
// freshPassPauses are the waits before such a dial asks again.
const freshPassFor = 10 * time.Second

var freshPassPauses = [...]time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second}

// askAgain dials, and again after each of freshPassPauses while the pass is fresh and the relay
// answers "unavailable".
func askAgain[T any](ctx context.Context, fresh bool, wait func(context.Context, time.Duration) bool, dial func() (T, error)) (T, error) {
	got, err := dial()
	for _, pause := range freshPassPauses {
		var no *relay.RefusedError
		if !fresh || !errors.As(err, &no) || no.Reason != relay.ReasonUnavailable || !wait(ctx, pause) {
			break
		}
		got, err = dial()
	}
	return got, err
}

// relayFallback reports whether a failed direct dial may be retried through a relay: the plan had
// no direct suite (D21 rule 4) or no direct carrier could be opened. A refused handshake is not
// retried: the peer answered, and a relay would not change the answer.
func relayFallback(err error, opt DialOpt) bool {
	if opt.Carrier != nil || opt.CarrierFunc != nil {
		return false
	}
	return errors.Is(err, carrier.ErrNeedRelay) || errors.Is(err, errCarrierDial) || errors.Is(err, errPolicyBlocked)
}

// ErrRelayRequired (relay-required) is a dial that may only go through a relay and found no way through one.
var ErrRelayRequired = errors.New("node: relay-required")

// errCarrierDial marks "no direct carrier could be opened" (the handshake never started).
var errCarrierDial = errors.New("node: carrier dial")

// onIncoming answers INCOMING from a relay of ours (R opens the stream on the session we dialed).
// Anything arriving on a session the peer dialed is not a relay of ours and is refused: otherwise any
// peer could make this node run handshakes for circuits nobody registered.
func (c *relayClient) onIncoming(ctx context.Context, p relay.Peer, st *mux.Stream, first frame.Frame) {
	r := c.r
	est := r.sessionBySID(p.SID)
	if est == nil || est.Role != session.RoleInitiator {
		c.dropped[droppedNotARelay].Add(1)
		st.Reset(frame.CodeRefused)
		return
	}
	var freed sync.Once
	if !c.takePlace(ctx) {
		if ctx.Err() == nil {
			c.dropped[droppedBusy].Add(1)
		}
		st.Reset(frame.CodeOverloaded)
		return
	}
	defer freed.Do(func() { <-c.sem })
	var (
		pass           access.Info
		byMeet         bool // the circuit came by the meeting secret of the account
		byPass         = r.answersByPassOnly()
		shaken, closed func()
	)
	in, err := relay.AnswerFrame(st, first, [32]byte(p.Node), r.dg.hub, func(typ uint64, b []byte) error {
		return est.Session.SendDatagram(typ, b)
	},
		func(in relay.Incoming) bool {
			if in.Mode == relay.ModeDatagram {
				// a datagram circuit pairs with a stream circuit of the peer that offers it (DGRAM_ATTACH)
				// and is no handshake: it takes no slot of a pass, but it is held only for a node this one
				// has a live session with, and the rendezvous ID has to be one it answers now
				if !c.mayHoldDatagrams(in.Source) {
					return false
				}
				if byPass {
					found, ok := r.answerable(in.Target)
					byMeet = ok && found.Kind == 0
					return ok
				}
				return true
			}
			if !byPass {
				return true
			}
			// Only a rendezvous ID of a pass that is active now is answered.
			found, ok := r.answerable(in.Target)
			if !ok {
				return false
			}
			pass, byMeet = found, found.Kind == 0
			var inv *access.PassID
			if found.Kind == access.Invitation {
				inv = &found.ID
			}
			if byMeet {
				ok, shaken, closed = c.takeMeet([32]byte(in.Target), in.Source)
				return ok
			}
			ok, shaken, closed = c.takeCircuit([32]byte(in.Target), inv, in.Source)
			return ok
		},
		func(in relay.Incoming) (agreed bool) {
			why := "called by the meeting secret, which gives no addresses"
			defer func() {
				if !agreed && len(in.Source) == 32 {
					r.noteNoDirect([32]byte(in.Source), why)
				}
			}()
			// No address exchange on the meeting ID: every contact holds the secret.
			if byMeet {
				return false
			}
			// No address exchange on an invitation ID, nor with a redeemer the user has not accepted.
			why = "the pass of the call gives no address"
			if byPass && r.ReachOnly() && (pass.Kind != access.Personal || pass.Pending || !r.directContact(pass.Contact)) {
				return false
			}
			// Whoever the relay names as the caller (the node it authenticated on its session) has to be
			// one that may learn the address, where the application says who may: the other end is told
			// it by the relay as soon as this end agrees, whatever happens to the datagrams after.
			why = peerNotAllowed
			if !byPass && r.hidesAddress() && !(len(in.Source) == 32 && r.directContact([32]byte(in.Source))) {
				return false
			}
			why = r.directOwnRefusal()
			return why == ""
		})
	if shaken != nil {
		defer shaken()
	}
	if err == nil && in.Datagram != nil {
		c.hold(est, in)
		// The stream of a datagram circuit anchors it: whoever owns this handler closes the stream
		// when it returns, which would end the circuit at the relay. It waits for the circuit instead,
		// and gives its slot back first: a circuit is no handshake.
		freed.Do(func() { <-c.sem })
		select {
		case <-in.Datagram.Done():
		case <-ctx.Done():
		}
		return
	}
	if err != nil || in.Stream == nil {
		c.countUnanswered(ctx, err)
		if closed != nil {
			closed()
		}
		return
	}
	if closed != nil {
		done := in.Stream.Done()
		go func() {
			<-done
			closed()
		}()
	}
	in.Stream.SetRelayDevice(est.Peer.DeviceID)
	r.serveCarrierAs(ctx, in.Stream, mux.PathRelay, in.PeerAddr)
}

// maxMeetCircuits bounds the live circuits answered by the meeting secret of the account.
const maxMeetCircuits = 32

// takeMeet is takeCircuit for a circuit by the meeting ID, which every contact holds: one caller has
// one such circuit at a time, and all of them together at most maxMeetCircuits. A caller the relay
// does not name counts against the total only.
func (c *relayClient) takeMeet(id [32]byte, source []byte) (ok bool, shaken, closed func()) {
	var who [32]byte
	named := len(source) == len(who)
	copy(who[:], source)
	c.mu.Lock()
	if c.meetN >= maxMeetCircuits || named && c.meet[who] > 0 {
		c.mu.Unlock()
		return false, nil, nil
	}
	c.meetN++
	if named {
		c.meet[who]++
	}
	c.mu.Unlock()
	var once sync.Once
	free := func() {
		once.Do(func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.meetN--
			if named {
				freeSlot(c.meet, who)
			}
		})
	}
	ok, shaken, _ = c.takeCircuit(id, nil, nil)
	if !ok {
		free()
		return false, nil, nil
	}
	return true, shaken, free
}

// notePeerAddr remembers the PEER_ADDR of the newest circuit of a session, also of one that only
// added a path, for the engine of the session (services.md §6.4).
func (c *relayClient) notePeerAddr(sess *mux.Session, pa netip.AddrPort, relayDevice [32]byte) {
	if !pa.IsValid() {
		return
	}
	c.mu.Lock()
	_, known := c.pendingAddr[sess]
	c.pendingAddr[sess] = seenPeer{pa, relayDevice}
	ps := c.engines[sess]
	if ps != nil {
		ps.peerAddr, ps.relay = pa, relayDevice
	}
	c.mu.Unlock()
	if ps != nil {
		ps.eng.Kick() // an engine that waits for an address to punch at has one now
	}
	if known {
		return
	}
	go func() {
		<-sess.Done()
		c.mu.Lock()
		delete(c.pendingAddr, sess)
		c.mu.Unlock()
	}()
}

// seenPeer is a PEER_ADDR with the relay that sent it.
type seenPeer struct {
	addr  netip.AddrPort
	relay [32]byte
}

// startPunch registers the punch engine of a relayed session. The initiator also runs it.
func (c *relayClient) startPunch(est *session.Established, role punch.Role, peerAddr netip.AddrPort, relayDevice [32]byte, noAsk string) *punchState {
	r := c.r
	c.mu.Lock()
	if ps, ok := c.engines[est.Session]; ok {
		c.mu.Unlock()
		return ps
	}
	if !peerAddr.IsValid() {
		seen := c.pendingAddr[est.Session]
		peerAddr, relayDevice = seen.addr, seen.relay
	}
	ps := &punchState{est: est, peerAddr: peerAddr, relay: relayDevice, noAsk: noAsk}
	ps.eng = punch.New(punch.Config{
		Role: role, Link: est.Session, Net: &netOnUse{get: func() punch.Net {
			return r.cfg.PunchNet.Net(DeviceID(est.Peer.DeviceID), role)
		}},
		Clock:   r.carrierClock,
		Rules:   func() punch.Rules { return c.rules(ps) },
		Allowed: func() bool { return c.allowed(ps) },
		// asked of the session, not remembered: a direct path that died is punched for again
		HasDirect: func() bool { return est.Session.Usable(mux.PathDirect) },
		Bind: func(ctx context.Context, cr mux.Carrier) error {
			// a punched path carries nothing until it has answered (wire.md §8.6); the relay path
			// stays the active one meanwhile
			if _, err := r.addPathTo(ctx, est, DialOpt{Carrier: cr, unproven: true}, false); err != nil {
				return err
			}
			return nil
		},
		Budget:   r.punchBudget,
		Birthday: c.birthdayFor(ps),
		OwnNAT:   r.natInfo,
		OwnID:    [32]byte(r.Self().NodeID),
		PeerID:   [32]byte(est.Peer.NodeID),
	})
	c.engines[est.Session] = ps
	c.mu.Unlock()
	sess := est.Session
	go func() {
		<-sess.Done()
		ps.eng.Close()
		c.mu.Lock()
		delete(c.engines, sess)
		c.mu.Unlock()
	}()
	if role == punch.Initiator && r.track() {
		go func() {
			defer r.wg.Done()
			ctx, cancel := context.WithCancel(r.ctx)
			defer cancel()
			go func() {
				select {
				case <-sess.Done():
					cancel()
				case <-ctx.Done():
				}
			}()
			_ = ps.eng.Maintain(ctx)
		}()
	}
	return ps
}

// peerAddrFor is the PEER_ADDR held for a session.
func (c *relayClient) peerAddrFor(sess *mux.Session) netip.AddrPort {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ps := c.engines[sess]; ps != nil && ps.peerAddr.IsValid() {
		return ps.peerAddr
	}
	return c.pendingAddr[sess].addr
}

// rules are the target rules of services.md §6.4 step 2 for this session.
func (c *relayClient) rules(ps *punchState) punch.Rules {
	var rl punch.Rules
	c.mu.Lock()
	pa, relayDevice := ps.peerAddr, ps.relay
	c.mu.Unlock()
	if pa.IsValid() {
		rl.PeerIP = pa.Addr()
	}
	// whether both ends sit behind one NAT is what the relay that sent PEER_ADDR sees; without its
	// report, the node's public address
	if seen, ok := c.r.seenBy(relayDevice); ok {
		rl.OwnIP = seen
	} else if own, ok := c.r.PublicAddr(); ok {
		rl.OwnIP = own
	}
	ps.cardOnce.Do(func() {
		if ps.est == nil || ps.est.Peer == nil {
			return
		}
		if card, err := objects.VerifyCard(ps.est.Peer.Raw, c.r.carrierClock.Now()); err == nil {
			for _, a := range card.Addrs() {
				// A card address the country policy keeps UDP away from is no punch target (M5).
				if ip, err := netip.ParseAddr(a.GetHost()); err == nil && c.r.udpAllowedTo(ip) {
					ps.cardIPs = append(ps.cardIPs, ip)
				}
			}
		}
	})
	rl.CardIPs = ps.cardIPs
	return rl
}

// allowed: punching needs this node's own conditions (directOwn), the feature, a peer that may learn
// the address, and the peer in the same country (noise3 is confined to one country, D21 rule 2)
// unless both ends sit behind one NAT. A refusal is noted for the journal and the report.
func (c *relayClient) allowed(ps *punchState) bool {
	if ps.est.Session.GoingAway() {
		return false
	}
	why := c.refusal(ps)
	if why != "" {
		c.r.noteNoDirect(ps.est.Peer.NodeID, why)
		return false
	}
	c.r.forgetNoDirect(ps.est.Peer.NodeID)
	return true
}

// refusal is the first condition that keeps this session from punching, in words; "" when none does.
func (c *relayClient) refusal(ps *punchState) string {
	r := c.r
	if why := r.directOwnRefusal(); why != "" {
		return why
	}
	if !ps.est.HasFeature(frame.FeaturePathMigration) {
		return noPathMigration
	}
	if r.accessMgr != nil && r.barred(ps.est.Peer.NodeID) {
		return "peer is barred"
	}
	// A node without a listener offers its addresses to contacts and members of shared spaces only.
	if r.hidesAddress() && !r.directContact(ps.est.Peer.NodeID) {
		return peerNotAllowed
	}
	rl := c.rules(ps)
	ip := rl.PeerIP
	if !ip.IsValid() && len(rl.CardIPs) > 0 {
		ip = rl.CardIPs[0]
	}
	if !ip.IsValid() {
		if ps.noAsk != "" {
			return "peer address unknown: " + ps.noAsk
		}
		return "peer address unknown"
	}
	// The country policy first: a row with udp=false forbids punching even behind one NAT.
	if !r.udpAllowedTo(ip) {
		return "udp to the peer is closed by the route policy"
	}
	if rl.PeerIP.IsValid() && rl.OwnIP.IsValid() && rl.PeerIP.Unmap() == rl.OwnIP.Unmap() {
		return ""
	}
	pc, ok := r.Country(ip.Unmap())
	switch {
	case !ok || pc == "":
		return "peer country unknown"
	case pc != r.directCountry():
		return "peer is in another country"
	}
	return ""
}

// onPunch routes PUNCH_OFFER and PUNCH_SYNC to the engine of the session; the answering end creates
// its engine on the first frame.
func (c *relayClient) onPunch(sess *mux.Session, f frame.Frame) {
	c.mu.Lock()
	ps := c.engines[sess]
	c.mu.Unlock()
	if ps == nil {
		// The engine is made whatever the conditions say: a side that may not punch answers the
		// offer with an empty one.
		if !c.r.punchEnabled() {
			return
		}
		est := c.r.estOf(sess)
		if est == nil {
			c.holdEarly(sess, f)
			return
		}
		if est.Role != session.RoleResponder || est.Kind != mux.PathRelay {
			return
		}
		ps = c.startPunch(est, punch.Responder, netip.AddrPort{}, [32]byte{}, "")
	}
	ps.eng.HandleControl(f)
}

const (
	maxEarlySessions = 64 // sessions with held PUNCH frames at once
	maxEarlyFrames   = 4  // frames held per session
)

// holdEarly keeps a PUNCH frame of a session that is not in the table yet (a hidden node books its
// pass first, F1). takeAccepted replays them through sessionReady.
func (c *relayClient) holdEarly(sess *mux.Session, f frame.Frame) {
	c.mu.Lock()
	defer c.mu.Unlock()
	q, known := c.early[sess]
	if !known {
		if len(c.early) >= maxEarlySessions {
			return
		}
		go func() {
			<-sess.Done()
			c.mu.Lock()
			delete(c.early, sess)
			c.mu.Unlock()
		}()
	}
	if len(q) < maxEarlyFrames {
		c.early[sess] = append(q, f)
	}
}

// sessionReady replays the PUNCH frames held for a session that has just entered the table.
func (c *relayClient) sessionReady(sess *mux.Session) {
	c.mu.Lock()
	q := c.early[sess]
	delete(c.early, sess)
	c.mu.Unlock()
	for _, f := range q {
		c.onPunch(sess, f)
	}
}

// estOf finds the Established of a mux session in the table.
func (r *Runtime) estOf(sess *mux.Session) *session.Established {
	if r.table == nil {
		return nil
	}
	for _, est := range r.table.Sessions() {
		if est != nil && est.Session == sess {
			return est
		}
	}
	return nil
}

// registerPoll is how often a hidden or unlisted node checks that its relays hold its rendezvous IDs
// (jittered ±20 %, AD13). A relay that restarted, a new contact and the change of day are all caught
// within one poll.
const (
	registerPoll  = 30 * time.Second
	registerRetry = 3 * time.Second // while a relay does not hold the IDs yet, or none is connected
)

// registerLoop keeps a hidden or unlisted node registered, under rendezvous IDs only, at every relay
// it holds a session with (services.md §6.3). The node never sends its node ID to a relay.
func (c *relayClient) registerLoop(ctx context.Context) {
	r := c.r
	done := map[*mux.Session]string{} // session → fingerprint of what its relay holds
	fails := 0
	for ctx.Err() == nil {
		poll := registerPoll
		all, failed := c.registerOnce(ctx, done)
		switch {
		case failed:
			poll = jittered(registerBackoff(fails))
			fails++
		case !all:
			poll, fails = registerRetry, 0
		default:
			fails = 0
		}
		d := poll - poll/5 + time.Duration(mrand.Int64N(int64(poll)*2/5+1))
		ch := make(chan struct{})
		t := r.carrierClock.AfterFunc(d, func() { close(ch) })
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-ch:
		case <-c.kick:
			t.Stop()
		}
	}
}

// registerOnce registers the current IDs at every relay that does not hold them yet.
func (c *relayClient) registerOnce(ctx context.Context, done map[*mux.Session]string) (all, failed bool) {
	r := c.r
	// secrets is what a relay that binds a rendezvous takes; unbound is what any relay takes: the
	// secrets one other party holds. A shared one (an invitation, the standing link) is registered
	// only where nobody else who holds it can take the calls (W3: fail closed).
	var secrets, unbound [][]byte
	now := r.clock.Now()
	reachOnly := r.ReachOnly()
	if reachOnly {
		// Every pass the node can be reached by, the invitations included, the most important first
		// (drafts/reach-card.md §5).
		if err := r.accessMgr.Promote(); err != nil {
			r.log.Debug("node: pending passes", "err", err)
		}
		for _, in := range r.accessMgr.Reachable() {
			secrets = append(secrets, in.Secret)
			if in.Kind == access.Personal {
				unbound = append(unbound, in.Secret)
			}
		}
		if over := len(secrets) - relay.MaxRegisterIDs/2; over > 0 {
			r.log.Warn("node: the entry node holds no more IDs; some contacts cannot reach this node", "left out", over)
		}
	} else {
		list, err := r.accessMgr.List(ctx)
		if err != nil {
			return false, false
		}
		for _, in := range list {
			if in.Kind == access.Personal && in.State == access.Active && len(in.Secret) > 0 {
				secrets = append(secrets, in.Secret)
			}
		}
		unbound = secrets
	}
	// The meeting secret of the account goes to relays that bind a rendezvous only: every contact
	// holds it.
	meet, err := r.MeetSecret()
	if err != nil {
		r.log.Debug("node: meeting secret", "err", err)
	}
	build := func(secrets [][]byte, meet []byte) (punch.IDSet, string) {
		set := registrationSet(secrets, meet, reachOnly, now)
		h := sha256.New()
		for _, id := range append(append([][32]byte(nil), set.Today...), set.Tomorrow...) {
			h.Write(id[:])
		}
		return set, fmt.Sprintf("%d/%d/%x", set.Day, len(set.Tomorrow), h.Sum(nil))
	}
	boundSet, boundPrint := build(secrets, meet)
	anySet, anyPrint := build(unbound, nil)
	live := map[*mux.Session]bool{}
	all = true
	seen := 0
	for _, est := range r.table.Sessions() {
		if est == nil || est.Peer == nil || est.Session == nil || est.Role != session.RoleInitiator ||
			est.Peer.Flags&objects.FlagRelay == 0 || !liveSession(est) {
			continue
		}
		live[est.Session] = true
		seen++
		set, print := anySet, anyPrint
		if bindsRendezvous(est.Session) {
			set, print = boundSet, boundPrint
		}
		if len(set.Today) == 0 || done[est.Session] == print {
			continue
		}
		open := hopOf(est).Open
		rctx, cancel := context.WithTimeout(ctx, 2*relay.RegisterTimeout)
		_, err1 := relay.RegisterIDs(rctx, open, set.Today, set.Day)
		var err2 error
		if len(set.Tomorrow) > 0 {
			_, err2 = relay.RegisterIDs(rctx, open, set.Tomorrow, set.Day+1)
		}
		cancel()
		if err1 == nil {
			c.setHeld(est.Session, set.Today) // REGISTERED answers success only for the whole request
		}
		if err1 == nil && err2 == nil {
			done[est.Session] = print
		} else {
			all, failed = false, true
		}
	}
	for s := range done {
		if !live[s] {
			delete(done, s)
			c.setHeld(s, nil)
		}
	}
	return all && seen > 0, failed
}

// meetTomorrow is how long before the end of a UTC day tomorrow's ID of the meeting secret is
// registered too.
const meetTomorrow = 10 * time.Minute

// registrationSet is the IDs to register at a relay at now: those of the pass secrets and, in a
// place kept for it ahead of them, that of the meeting secret (nil: none).
func registrationSet(secrets [][]byte, meet []byte, reachOnly bool, now time.Time) punch.IDSet {
	room := relay.MaxRegisterIDs
	if meet != nil {
		room -= 2
	}
	set := punch.IDs(secrets, now, room)
	if reachOnly && now.UTC().Hour() < 22 {
		// Each ID holds a slot until its day ends: tomorrow's are registered in the last two hours.
		set.Tomorrow = nil
	}
	if meet != nil {
		set.Today = append([][32]byte{punch.RendezvousID(meet, set.Day)}, set.Today...)
		if punch.Day(now.Add(meetTomorrow)) != set.Day {
			set.Tomorrow = append([][32]byte{punch.RendezvousID(meet, set.Day+1)}, set.Tomorrow...)
		}
	}
	return set
}

// registerBackoff is the pause after fails consecutive polls with a relay that did not take the IDs.
func registerBackoff(fails int) time.Duration {
	d := registerRetry
	for i := 0; i < fails && d < registerPoll*10; i++ {
		d *= 2
	}
	return min(d, registerPoll*10)
}
