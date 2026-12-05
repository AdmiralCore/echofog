package node

import (
	"context"
	"net/netip"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/relay"
	"github.com/echofog/echofog-core/internal/v2/service"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// relaysForOthers is the platform policy of relay/2 (platforms.md §2): a node serves circuits for
// others only with the relay role, and never on a metered network or on a phone (the mobile
// profile has no background relaying and a small memory budget).
func relaysForOthers(p Profile) bool {
	return p.HasRole(RoleRelay) && !p.Metered && !p.Mobile()
}

// relayLimits returns the relay limits of the profile: mem_cap_mb allows at most 16 circuits.
func relayLimits(p Profile) relay.Limits { return relay.Limits{MemCapMB: p.MemCapMB} }

// anchorPerSession is how many circuits a server that relays carries for one session: a node that a
// space of a hundred writes to is reached through its anchor by all of them at once. Others keep the
// limit of services.md §6.5.
const anchorPerSession = 256

// anchorTotal is how many circuits an anchor carries in all: one node reached by many takes at most
// an eighth of them.
const anchorTotal = 8 * anchorPerSession

// DefaultRelayTotal is how many circuits a server carries in all unless its profile says otherwise.
const DefaultRelayTotal = anchorTotal

// registerRelay registers relay/2 (T6.1) when the profile allows relaying for others. Otherwise the
// service is not offered and a peer's CONNECT gets UNSUPPORTED like for any service the node lacks.
func (r *Runtime) registerRelay() {
	spec, ok := service.Builtin(service.Relay)
	if !ok {
		return
	}
	// Every node answers INCOMING from the relays it dialed (the client side of relay/2, T6.2). Only a
	// node that may relay for others serves CONNECT and REGISTER; the others end such streams with
	// CodeServiceUnsupported.
	serves := relaysForOthers(r.cfg.Profile)
	limits := relayLimits(r.cfg.Profile)
	if r.cfg.Profile.Platform == PlatformServer {
		limits.PerSession = anchorPerSession
		if r.cfg.RelayPerSession > 0 {
			limits.PerSession = r.cfg.RelayPerSession
		}
		limits.Total = anchorTotal
		if r.cfg.RelayTotal > 0 {
			limits.Total = r.cfg.RelayTotal
		}
	}
	if v := r.cfg.RelayServerLimits.PerCircuit; v != 0 {
		limits.PerCircuit = v
	}
	cfg := relay.ServerConfig{Directory: relayDirectory{r}, Limits: limits,
		Refuse: !serves, Incoming: r.relayc.onIncoming, Echo: r.answerReach}
	if serves && r.cfg.Profile.Platform == PlatformServer {
		// a server that relays tells a node whether it is reached from outside (K10)
		cfg.Self, cfg.Reach, cfg.Sign = [32]byte(r.identity.NodeID), r.reachBack, r.signReach
	}
	srv := relay.NewServer(cfg)
	r.relaySrv = srv
	r.Register(spec, func(ctx context.Context, p Peer, st *mux.Stream) {
		// A stream waits for a running forgetRelayNode: nothing a new session of the node
		// registers falls to the clean-up of the old one.
		r.relayForget.Lock()
		r.relayForget.Unlock() //nolint:staticcheck // a barrier, not a critical section
		srv.Handle(ctx, r.relayPeer(p, nil), st)
	})
	r.logIncomingDrops()
	if !serves {
		return
	}
	port := r.Datagrams(frame.DgramRelay)
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer port.Close()
		for {
			d, err := port.Receive(r.ctx)
			if err != nil {
				return
			}
			srv.HandleDatagram(r.relayPeer(d.Peer, r.sendDatagramTo(d.Peer.SID)), d.Payload)
		}
	}()
	r.logRelayMetrics(srv)
}

func (r *Runtime) signReach(msg []byte) ([]byte, error) {
	if r.reachSignHook != nil {
		return r.reachSignHook(msg)
	}
	return r.cfg.Device.Sign(msg)
}

// relayMetricsEvery is how often a node that serves relays writes what its circuits carry.
const relayMetricsEvery = 5 * time.Second

// relayRefusalsEvery is how often such a node writes how many circuits it refused, and why.
const relayRefusalsEvery = time.Minute

// logRelayMetrics writes a line a circuit that carries enough, and one for the node, every
// relayMetricsEvery (STREAM-METRICS-1c). A node with no log writes nothing.
func (r *Runtime) logRelayMetrics(srv *relay.Server) {
	if r.log == nil {
		return
	}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		tick := time.NewTicker(relayMetricsEvery)
		defer tick.Stop()
		refusals := time.NewTicker(relayRefusalsEvery)
		defer refusals.Stop()
		for {
			select {
			case <-r.ctx.Done():
				return
			case now := <-tick.C:
				srv.LogMetrics(r.log, now)
			case <-refusals.C:
				srv.LogRefusals(r.log)
			}
		}
	}()
}

// RelayStats are the counters of this node's relay side; nil before the modules are registered.
func (r *Runtime) RelayStats() *relay.Stats {
	if r.relaySrv == nil {
		return nil
	}
	return r.relaySrv.Stats()
}

// forgetRelayNode drops what this node's relay holds for the peer of an ended session, unless the
// node has another live one: a node that left cannot be called, and its registrations must not
// stay until the day ends.
func (r *Runtime) forgetRelayNode(ended *session.Established) {
	if r.relaySrv == nil || ended.Peer == nil || r.table == nil {
		return
	}
	r.relayForget.Lock()
	defer r.relayForget.Unlock()
	for _, est := range r.table.Sessions() {
		if est == nil || est == ended || est.Session == nil || est.Peer == nil || est.Peer.NodeID != ended.Peer.NodeID {
			continue
		}
		select {
		case <-est.Session.Done():
		default:
			return
		}
	}
	r.relaySrv.ForgetNode(ended.Peer.NodeID)
}

// relayPeer describes the authenticated session of the sender; nothing in it comes from a frame.
func (r *Runtime) relayPeer(p Peer, send func(uint64, []byte) error) relay.Peer {
	if r.reachRemoteHook.IsValid() {
		p.Remote = r.reachRemoteHook
	}
	if send == nil {
		send = r.sendDatagramTo(p.SID)
	}
	return relay.Peer{Node: [32]byte(p.Node), Device: [32]byte(p.Device), SID: p.SID,
		Remote: p.Remote, SendDatagram: send, OfferMedia: r.offerMediaTo(p.SID)}
}

// offerMediaTo tells the carrier of the session with sid how much a relay is about to forward to it.
func (r *Runtime) offerMediaTo(sid [16]byte) func(int) {
	return func(n int) {
		if est := r.sessionBySID(sid); est != nil {
			est.Session.OfferMedia(n)
		}
	}
}

func (r *Runtime) sendDatagramTo(sid [16]byte) func(uint64, []byte) error {
	return func(typ uint64, payload []byte) error {
		est := r.sessionBySID(sid)
		if est == nil {
			return ErrNoSession
		}
		return est.Session.SendDatagram(typ, payload)
	}
}

func (r *Runtime) sessionBySID(sid [16]byte) *session.Established {
	if r.table == nil {
		return nil
	}
	for _, est := range r.table.Sessions() {
		if est != nil && est.SID == sid && est.Session != nil {
			return est
		}
	}
	return nil
}

// relayDirectory is R's view of its connected nodes: the live sessions of the session table.
type relayDirectory struct{ r *Runtime }

// inviteCandidate is one session of a node that the relay could invite.
type inviteCandidate struct {
	id     int
	path   bool
	active time.Time
}

// pickInvite is the index of the session to invite, or -1: one with a path wins over one without, and
// of those the one that was active last. The table is a map, so the order of its sessions says
// nothing: an account that restored on another device has the session of the old one beside the new
// one until the old one is swept, and the old one never answers.
func pickInvite(cands []inviteCandidate) int {
	best := -1
	for i, c := range cands {
		if best < 0 || (c.path && !cands[best].path) || (c.path == cands[best].path && c.active.After(cands[best].active)) {
			best = i
		}
	}
	return best
}

func (d relayDirectory) Lookup(node [32]byte) (relay.Target, bool) {
	if d.r.table == nil {
		return nil, false
	}
	var cands []inviteCandidate
	var ests []*session.Established
	for _, est := range d.r.table.Sessions() {
		if est == nil || est.Peer == nil || est.Session == nil || est.Peer.NodeID != node {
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
		_, _, hasPath := est.Paths()
		cands = append(cands, inviteCandidate{id: len(ests), path: hasPath, active: lastActivity(est)})
		ests = append(ests, est)
	}
	if i := pickInvite(cands); i >= 0 {
		return relayTarget{d.r, ests[i]}, true
	}
	return nil, false
}

type relayTarget struct {
	r   *Runtime
	est *session.Established
}

func (t relayTarget) OpenStream(ctx context.Context) (*mux.Stream, error) {
	return t.est.Session.OpenStream(ctx, service.Relay, 2)
}

// Listed is false for unlisted nodes: they are never served by node ID (services.md §6.3).
func (t relayTarget) Listed() bool { return t.est.Peer.Flags&objects.FlagUnlisted == 0 }

func (t relayTarget) Peer() relay.Peer {
	var remote netip.AddrPort = t.est.Remote
	return relay.Peer{Node: t.est.Peer.NodeID, Device: t.est.Peer.DeviceID, SID: t.est.SID, Remote: remote,
		SendDatagram: func(typ uint64, p []byte) error { return t.est.Session.SendDatagram(typ, p) }}
}

// RelayCandidates lists the nodes this node could use as R: its live sessions, with the card
// flags of each (relay.Choose keeps the relay-flag ones). Relays learned through PEX become
// candidates once a session to them exists; pex asks specifically for relay cards while none is
// known (pex.Service.Ask).
func (r *Runtime) RelayCandidates() []relay.Candidate {
	if r.table == nil {
		return nil
	}
	var out []relay.Candidate
	for _, est := range r.table.Sessions() {
		if est == nil || est.Peer == nil || est.Session == nil {
			continue
		}
		select {
		case <-est.Session.Done():
			continue
		default:
		}
		out = append(out, relay.Candidate{Node: est.Peer.NodeID, Device: est.Peer.DeviceID,
			Flags: est.Peer.Flags, Connected: !est.Session.GoingAway()})
	}
	return out
}
