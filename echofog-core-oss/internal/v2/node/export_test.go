package node

// Test seams: the runtime keeps these internals unexported; the external tests use them to check
// that the platform flags and typed events are actually wired, without widening the public API.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/lan"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/routepolicy"
	"log/slog"
	"net"
	"net/netip"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/portmap"
	"github.com/echofog/echofog-core/internal/v2/punch"
	"github.com/echofog/echofog-core/internal/v2/relay"
	"github.com/echofog/echofog-core/internal/v2/service"
	"github.com/echofog/echofog-core/internal/v2/session"
	"time"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/secret"
)

// ForgetReachEntryForTest drops what the reach store holds for a node, and nothing else: the state
// before the node gave this one a secret of its own.
func (r *Runtime) ForgetReachEntryForTest(n NodeID) error {
	return r.reach.store.forgetNode([32]byte(n))
}

// OldRelayForTest makes a node a relay that does not offer bound-rendezvous.
func OldRelayForTest(c *Config) { c.noBoundRendezvous = true }

// RelayRegistrationsForTest is how many rendezvous IDs this node's relay holds for a node.
func (r *Runtime) RelayRegistrationsForTest(n NodeID) int { return r.relaySrv.Registrations(n) }

// HoldsRendezvousForTest says whether a relay this node holds a session with took the ID.
func (r *Runtime) HoldsRendezvousForTest(id [32]byte) bool { return r.relayc.holds(id) }

// KickReachRegisterForTest asks the register loop to run now.
func (r *Runtime) KickReachRegisterForTest() { r.relayc.kickRegister() }

var (
	// LANDirectory is what the nearby-contacts directory sees for the contacts.
	LANDirectory = func(r *Runtime, ds ...DeviceID) []lan.Device {
		var cs []LANContact
		for _, d := range ds {
			cs = append(cs, LANContact{Device: d})
		}
		return lanDirectory{r: r, contacts: func() []LANContact { return cs }}.Devices()
	}
	// LANBound says whether the newest card's hs key of the device is bound to it in the binding table.
	LANBound = func(r *Runtime, d DeviceID) bool {
		c := r.cards.Peer(d)
		if c == nil {
			return false
		}
		id, ok, _ := r.bindings.Lookup(c.HsKey.Key())
		return ok && id == [32]byte(d)
	}
	// LANDialCard runs the dial of a nearby-contacts event with a given card (auto-lan.md §5.2).
	LANDialCard = func(r *Runtime, ctx context.Context, ev lan.Event, card *objects.Card) {
		r.lanDialCard(ctx, ev, card, func() bool { return true })
	}
	// SetHealthy replaces the check that a session has a working path again.
	SetHealthy = func(r *Runtime, f func(*mux.Session) bool) { r.healthyFn = f }
	// RepairCardOf is the card a repair of the session would dial with.
	RepairCardOf = func(r *Runtime, sid [16]byte) *objects.Card { return r.repairCard(sid) }
	// TriggerPathFailing runs the reaction to a session left with one failing path.
	TriggerPathFailing = func(r *Runtime, s *mux.Session) { r.pathFailing(s, mux.PathFailure{}) }
	// SetRepairOpt sets what a repair dials with.
	SetRepairOpt = func(r *Runtime, opt DialOpt) { r.repairOpt = opt }
	// OpenSessions counts the live (not closed) sessions in the runtime's session table.
	OpenSessions = func(r *Runtime) int {
		n := 0
		for _, est := range r.table.Sessions() {
			select {
			case <-est.Session.Done():
			default:
				n++
			}
		}
		return n
	}
	// LimitsOf returns the pre-authentication limits of the accept path (handshake 11).
	LimitsOf = func(r *Runtime) *session.Limits { return r.limits }
	// CarrierMemory returns the working-suite memory of the runtime (SURV-2).
	CarrierMemory = func(r *Runtime) *carrier.Memory { return r.memory }
	// MarkUDPBlocked marks a network as one where the UDP carriers do not get through (SURV-2),
	// so a test does not have to run six real dials to reach the mark.
	MarkUDPBlocked = func(r *Runtime, netID string) { r.udpBlock.Mark(netID) }
	// PlanInfo is the D21 carrier view of the runtime (SURV-2 tests).
	PlanInfo = func(r *Runtime) carrier.LocalInfo { return r.planInfo() }
	// ObserverOf returns the runtime's own-address observer (wire.md §7.2).
	ObserverOf = func(r *Runtime) *session.Observer { return r.observer }
	// SetBeforeAdd installs the hook that runs before an accepted session enters the table.
	SetBeforeAdd = func(f func(*session.Established)) {
		if f == nil {
			beforeAdd.Store(nil)
			return
		}
		beforeAdd.Store(&f)
	}
	// SetBeforeServe installs the hook that runs in ensureServing before the goroutine is counted (stage 0) and inside it (stage 1).
	SetBeforeServe = func(f func(stage int)) {
		if f == nil {
			beforeServe.Store(nil)
			return
		}
		beforeServe.Store(&f)
	}
	// TableSessions lists the sessions of the runtime's table.
	TableSessions = func(r *Runtime) []*session.Established { return r.table.Sessions() }
	// ReServe forgets that the session is served and starts serving it again.
	ReServe = func(r *Runtime, est *session.Established) {
		r.serving.Delete(est.Session)
		r.ensureServing(est)
	}
	// LocalInfoOf returns the carrier-plan view built from the profile.
	LocalInfoOf = func(r *Runtime) carrier.LocalInfo { return r.planInfo() }
	// SessionLimitOf returns the limit of the running session table.
	SessionLimitOf = func(r *Runtime) int { return r.table.Max() }
	// NoteVisibility feeds one card visibility to the runtime (the card builder's Update hook).
	NoteVisibility = func(r *Runtime, v cards.Visibility) { r.noteVisibility(v) }
	// NoteListenerStopped reports a stopped accept loop.
	NoteListenerStopped = func(r *Runtime, err error) { r.listenerStopped(err) }
	// SetSecretObserver replaces secret.Observe for the memory-protection event test.
	SetSecretObserver = func(observe func(func(secret.Status))) { observeSecret = observe }
	// GreaseIntervalDefault exposes the default random interval.
	GreaseIntervalDefault func() time.Duration = defaultGreaseInterval
)

// HasHandler reports whether the runtime serves the service version (a registered module).
var HasHandler = func(r *Runtime, svc, version uint64) bool { return r.handlerFor(svc, version) != nil }
var RelaysForOthers = relaysForOthers

// SetDHTDialHook makes the DHT client of a runtime dial through the given options (memory carriers).
var SetDHTDialHook = func(r *Runtime, f func(*objects.Card) DialOpt) {
	r.dhtDialHook = f
	// The test networks live on private and loopback addresses.
	r.dhtClient.SetAllowNonRoutable(true)
}

// OwnDHTRecords returns what the runtime asks the DHT client to publish by itself.
var OwnDHTRecords = func(r *Runtime) [][]byte { return r.ownDHTRecords() }

// PeerCardOf returns the card the runtime uses for punching to peer: the card book first, then the
// card of a live session with that peer.
var PeerCardOf = func(r *Runtime, peer [32]byte) *objects.Card { return r.peerCard(DeviceID(peer)) }

// PunchRulesOf returns the target rules the runtime builds for a relayed session whose peer card is
// raw and whose PEER_ADDR is peer.
var PunchRulesOf = func(r *Runtime, raw []byte, peer netip.AddrPort) punch.Rules {
	ps := &punchState{peerAddr: peer, est: &session.Established{Peer: &handshake.CardInfo{Raw: raw}}}
	return r.relayc.rules(ps)
}

// CheckClockForTest runs the post-failure clock check (D36) as a failed dial would.
func (r *Runtime) CheckClockForTest() { r.maybeClockCheck() }

// AdmitVersionOf returns the handshake version admission of the runtime (T4.5).
var AdmitVersionOf = func(r *Runtime) func(uint32) bool { return r.admitVersion() }

// ReleaseCheckOf returns the release check handed to the DHT server.
var ReleaseCheckOf = func(r *Runtime) func(raw []byte, now time.Time) error { return r.releaseCheck() }

// RelayCardAddrDefault is the address rule F applies to relay cards.
var RelayCardAddrDefault = relayCardAddrDefault

// NextFetchPause is the pause of the mailbox fetch loop.
var NextFetchPause = nextFetchPause

// SetMailboxDialHook lets a test choose the dial options F uses to reach a mailbox relay (in-memory
// carriers).
var SetMailboxDialHook = func(r *Runtime, f func(*objects.Card) DialOpt) { r.mailboxDialHook = f }

// AllowRelayCardAddrs replaces the address check of relay cards; it returns the old check.
var AllowRelayCardAddrs = func(f func(netip.Addr) bool) func(netip.Addr) bool {
	old := relayCardAddrOK
	relayCardAddrOK = f
	return old
}

// MailboxReceiverTick runs one round of the node's mailbox receiver (the runtime also does it on a timer).
var MailboxReceiverTick = func(r *Runtime, ctx context.Context) error {
	if r.mailRecv == nil {
		return errors.New("no mailbox receiver")
	}
	return r.mailRecv.Tick(ctx)
}

// SetMailboxClientOpts lets a test choose the dial options of the node's mailbox client (in-memory carriers).
var SetMailboxClientOpts = func(r *Runtime, f func([32]byte) DialOpt) {
	r.mu.Lock()
	r.mailboxClientOpts = f
	r.mu.Unlock()
}

// MailboxQueues returns the current queues of the node's mailbox receiver.
var MailboxQueues = func(r *Runtime) []mailbox.QueueRef {
	if r.mailRecv == nil {
		return nil
	}
	return r.mailRecv.Queues()
}

// MailboxItems counts the items a mailbox relay holds (private queues).
var MailboxItems = func(r *Runtime) int { return r.mailboxItems() }

var (
	// NoteStall tells the runtime that a flow to ip stopped after bytes inbound bytes.
	NoteStall = func(r *Runtime, ip netip.Addr, bytes int) bool { return r.noteStall(ip, bytes) }
	// FrozenUntil is when the mark of the current network ends.
	FrozenUntil = func(r *Runtime) time.Time { return r.freeze.Until(r.NetworkID()) }
	// IsFrozen reports whether the runtime has marked its current network frozen.
	IsFrozen = func(r *Runtime) bool { return r.frozen() }
	// WrapFreeze wraps a connection to a foreign address the way the dial path does.
	WrapFreeze = func(r *Runtime, c net.Conn, ip netip.Addr) net.Conn { return r.freezeConn(c, ip) }
)

// NarrowPathOf returns the narrow-path marks of the runtime (T3.12).
var NarrowPathOf = func(r *Runtime) *carrier.NarrowPath { return r.narrow }

// Egress seams (T11.6a).
var (
	TCPOnly      = tcpOnly
	EgressDialer = func(e *Egress) (func(ctx context.Context, network, addr string) (net.Conn, error), error) {
		return e.dialer()
	}
	// PortMappingOf reports whether the effective profile still asks the router for ports.
	PortMappingOf = func(r *Runtime) bool { return r.cfg.Profile.PortMapping }
	// PortMapAdd exposes the manager the runtime built, to check it was built disabled.
	PortMapAdd = func(r *Runtime, proto portmap.Proto, port uint16) error { return r.pm.Add(proto, port) }
)

// PeerOfForLog runs the accept loop's peer view on a runtime that carries only what the branch
// reads: the log and the raw carrier clock.
var PeerOfForLog = func(log *slog.Logger, est *session.Established) Peer {
	r := &Runtime{log: log, carrierClock: systemClock{}}
	return r.peerOf(est)
}

// SURV-8 seams: the table row the dial uses and the intake of a rules file from a manifest.
var (
	DecideOf = func(r *Runtime, own string, dest routepolicy.DestClass) routepolicy.Decision {
		return r.decide(own, dest)
	}
	OfferRouteRules = func(r *Runtime, raw []byte) error { return r.offerRouteRules(raw) }
)

// NET-REDIAL-1 seams: the gap of redials per peer and the size of its table.
var (
	RedialAllowed = func(r *Runtime, peer DeviceID) bool { return r.redialAllowed(peer) }
	RedialTracked = func(r *Runtime) int {
		r.redialMu.Lock()
		defer r.redialMu.Unlock()
		return len(r.redialAt)
	}
)

// SetOpenService replaces what Open asks to open a stream on a session (NET-REDIAL-2: a session that is dead on demand).
var SetOpenService = func(r *Runtime, f func(context.Context, *mux.Session, *service.Policy, uint64) (*mux.Stream, error)) {
	r.openSvc = f
}

// CHAT-ADDR-1 seam: whether the chat directory may open a direct connection for a send.
// KeyMismatch is the mapping of an Open error to chat.ErrKeyMismatch.
var KeyMismatch = keyMismatch

var DirectChatAllowed = func(r *Runtime) bool { return r.directChatAllowed() }

// PairBackoff reports the penalty window of a carrier pair.
func PairBackoff(r *Runtime, host, sni string) (time.Time, bool) {
	return r.policy.Backoff(session.Pair{Host: host, SNI: sni})
}

// AcceptPathForTest takes a carrier as the accepting side of a PATH_BIND would.
func AcceptPathForTest(ctx context.Context, r *Runtime, g *mux.Guard) error {
	_, _, err := r.binder.Accept(ctx, g, mux.PathDirect)
	return err
}

// SessionHasFeature says whether the live session with a device negotiated a feature.
func (r *Runtime) SessionHasFeature(peer DeviceID, id uint16) bool {
	est := r.liveMainSession(peer)
	return est != nil && est.HasFeature(id)
}

// PeerAddrOf is the PEER_ADDR this node holds for its session with a device.
func (r *Runtime) PeerAddrOf(peer DeviceID) (netip.AddrPort, bool) {
	est := r.liveMainSession(peer)
	if est == nil {
		return netip.AddrPort{}, false
	}
	pa := r.relayc.peerAddrFor(est.Session)
	return pa, pa.IsValid()
}

// TakePunchAttempt counts an attempt against the node's budget of a target IP.
func (r *Runtime) TakePunchAttempt(ip netip.Addr) bool { return r.punchBudget.Take(ip) }

// AddRelayPathAsking opens one more circuit to the peer of a live session through a relay, asking
// for addresses, and binds it to the session as a relay path.
func (r *Runtime) AddRelayPathAsking(ctx context.Context, peer DeviceID) error {
	est := r.liveMainSession(peer)
	if est == nil {
		return ErrNoSession
	}
	card := r.peerCard(peer)
	if card == nil {
		return ErrNoPeerCard
	}
	own, _, dec := r.cardRoute(card)
	hops := r.relayc.hops(card.NodeID, card.DeviceID, r.entryFilter(dec, own), false)
	_, _, err := relay.Establish(ctx, hops, card.NodeID, func(ctx context.Context, cr mux.Carrier) (*session.Established, error) {
		_, err := r.addPathTo(ctx, est, DialOpt{Carrier: cr, PathKind: mux.PathRelay}, false)
		return est, err
	}, relay.ConnectOptions{WantAddr: true})
	return err
}

// RelayTargetForTest is the device the relay of this node invites for a rendezvous CONNECT of the account.
func (r *Runtime) RelayTargetForTest(account NodeID) (DeviceID, bool) {
	t, ok := relayDirectory{r}.Lookup([32]byte(account))
	if !ok {
		return DeviceID{}, false
	}
	return t.Peer().Device, true
}

// DirectUp says whether the live session with a device has a direct path that carries now.
func (r *Runtime) DirectUp(peer DeviceID) bool {
	est := r.liveMainSession(peer)
	return est != nil && est.Session.HealthyPath(mux.PathDirect)
}

// DirectPaths counts the direct paths the live session with a device still has, in any state.
func (r *Runtime) DirectPaths(peer DeviceID) int {
	est := r.liveMainSession(peer)
	if est == nil {
		return 0
	}
	return len(est.Session.PathsOfKind(mux.PathDirect))
}

// AbandonDirect ends every direct path of the live session with a device, the network staying whole.
func (r *Runtime) AbandonDirect(peer DeviceID) {
	if est := r.liveMainSession(peer); est != nil {
		for _, id := range est.Session.PathsOfKind(mux.PathDirect) {
			_ = est.Session.AbandonPath(id, frame.CodeNoError)
		}
	}
}

// ChatDeliverOpen sends env as chat/2 does over a session there already is.
func ChatDeliverOpen(ctx context.Context, r *Runtime, device DeviceID, env []byte) (uint32, error) {
	return r.chatLink().DeliverOpen(ctx, [32]byte(device), env)
}

// AnnounceQueuesForTest tells the contacts about the current queue as the fetch loop does after a round.
func (r *Runtime) AnnounceQueuesForTest() { r.announceQueues() }

// RelayUsedForTest is the device of the relay that carries the circuit dialed to the peer.
func (r *Runtime) RelayUsedForTest(peer [32]byte) [32]byte {
	r.relayc.mu.Lock()
	defer r.relayc.mu.Unlock()
	return r.relayc.lastRelay[peer]
}

// DeadRelaysForTest is how many IDs of relays whose circuit died are being avoided now.
func (r *Runtime) DeadRelaysForTest() int {
	dead, _ := r.relayc.dead.Active(r.clock.Now())
	return len(dead)
}

// RelayConnectsForTest is how many CONNECT the node's relay has taken.
func (r *Runtime) RelayConnectsForTest() uint64 { return r.relaySrv.Stats().Connects.Load() }

// DHTPingForTest is the liveness check the routing table makes (dhtPinger.Ping).
func (r *Runtime) DHTPingForTest(ctx context.Context, card *objects.Card) error {
	return dhtPinger{r}.Ping(ctx, card)
}

// DgramAttachesSeen is how many DGRAM_ATTACH frames of its session peers the node has handled.
func (r *Runtime) DgramAttachesSeen() uint64 { return r.dg.attachSeen.Load() }

// HeldDatagramCircuits is how many datagram circuits the node holds that no DGRAM_ATTACH has named.
func (r *Runtime) HeldDatagramCircuits() int {
	r.dg.mu.Lock()
	defer r.dg.mu.Unlock()
	return len(r.dg.held)
}

// MayHoldDatagrams says whether the node would accept a datagram circuit offered for a source node.
func (r *Runtime) MayHoldDatagrams(source []byte) bool { return r.relayc.mayHoldDatagrams(source) }

// OfferIntro hands the chat directory of a node an introduction, as a link or a letter would.
func OfferIntro(r *Runtime, account [32]byte, in *chatpb.Intro) error {
	return r.chatDirectory().(chat.Introducer).Offer(account, in)
}

// PrivateQueueOf is the queue this node writes to account into.
func PrivateQueueOf(r *Runtime, account [32]byte) []byte {
	got, ok := r.chatDirectory().(*chat.KnownDir).Introduced(account)
	if !ok {
		return nil
	}
	return got.Private.GetQueue()
}

// GroupCardLen is the length of the card of the group pass of a space.
func GroupCardLen(r *Runtime, ctx context.Context, space string) (int, error) {
	in, err := r.accessMgr.GroupPass(ctx, space)
	if err != nil {
		return 0, err
	}
	return len(in.Card), nil
}

// EndPersonalLink ends the link whose queue has this name, as its first introduction does.
func EndPersonalLink(r *Runtime, name string) { r.endPersonalLink(name) }

// said is a mail directory with one announcement.
type said struct{ t chat.MailTarget }

func (s said) Get([32]byte) (chat.MailTarget, bool) { return s.t, true }
func (said) Put([32]byte, chat.MailTarget) error    { return nil }

// AddressesWithKeysAlone is where letters reach account when only the keys of its introduction are
// kept and it has announced the queue t.
func AddressesWithKeysAlone(r *Runtime, account [32]byte, in *chatpb.Intro, t chat.MailTarget) (chat.PeerAddresses, error) {
	dir := r.chatDirectory().(*chat.KnownDir)
	if err := dir.OfferKeys(account, in); err != nil {
		return chat.PeerAddresses{}, err
	}
	return introAddresses{r: r, known: dir, announced: said{t}}.Addresses(account), nil
}
func (said) Delete([32]byte) {}

// LinkFetched and LinkIntroduced are what the receiver and chat tell of a letter of a link queue.
func LinkFetched(r *Runtime, name string, blob []byte) { r.linkFetched(mailbox.RoleLink, name, blob) }

// LinkIntroduced is told of an introduction that held in the letter blob.
func LinkIntroduced(r *Runtime, account [32]byte, blob []byte) { r.linkIntroduced(account, blob) }

// NamedRelay is the lookup of the relay a member record names.
func NamedRelay(r *Runtime, node [32]byte, hs, offered []byte) ([32]byte, []byte, bool) {
	return r.namedRelay(node, hs, offered)
}

// AddOwnDeviceListForTest hands the runtime a device list of its own account the way the DHT or a card would.
func (r *Runtime) AddOwnDeviceListForTest(raw []byte) error {
	dl, err := objects.VerifyDeviceList(raw, r.clock.Now())
	if err != nil {
		return err
	}
	r.sawList(dl.Env.Seq)
	return r.cardBook.AddDeviceList(dl)
}

// CurrentDeviceListForTest is the device list the runtime would publish now.
func CurrentDeviceListForTest(r *Runtime) ([]byte, error) { return r.currentDeviceList(r.clock.Now()) }

// OfferKeys hands the node the keys of a device of account without its addresses.
func OfferKeys(r *Runtime, account [32]byte, in *chatpb.Intro) error {
	return r.chatDirectory().(*chat.KnownDir).OfferKeys(account, in)
}

// MarkLinkedForTest marks the profile of r as a copy made by a device link.
func MarkLinkedForTest(r *Runtime) { _ = r.publishKV().Put([]byte(LinkedKey), []byte{1}) }

// DeliverOwnWireForTest hands r a wire that chat/2 would deliver as written by the device of this account named by its
// ID; next gets what is passed on to the rest of the node (nil: nobody).
func DeliverOwnWireForTest(r *Runtime, device [32]byte, metadata string, next ...func(chat.Incoming) error) error {
	var to func(chat.Incoming) error
	if len(next) > 0 {
		to = next[0]
	}
	return r.ownWires(to)(chat.Incoming{From: [32]byte(r.identity.NodeID), Device: device,
		Message: &chatpb.PersonalMessageProto{Metadata: metadata}})
}

// KeepDeviceListForTest puts raw in the place of the kept device list, as a profile finds it at its start.
func KeepDeviceListForTest(t interface{ Fatal(...any) }, r *Runtime, raw []byte) {
	r.devList.mu.Lock()
	defer r.devList.mu.Unlock()
	if err := r.publishKV().Put([]byte(devicesKey), raw); err != nil {
		t.Fatal(err)
	}
	r.devList.raw = raw
}

// OwnCardSeqForTest is the number of the kept card of the device; 0: none.
func OwnCardSeqForTest(r *Runtime, device [32]byte) uint64 {
	_, c, ok := r.keptCardOf(device)
	if !ok {
		return 0
	}
	return c.Seq
}

// SetOwnDirectoryForTest puts d in the place of the DHT for the records of the own devices and ends the rest between
// two looks; the returned func gives the rest back.
func SetOwnDirectoryForTest(r *Runtime, d ownDirectory) func() {
	r.own.mu.Lock()
	r.own.dir, r.own.asListed = d, true
	r.own.published = nil
	r.own.mu.Unlock()
	pause := ownLookupPause
	ownLookupPause = 0
	return func() { ownLookupPause = pause }
}

// AgeOwnCardForTest makes the card of this device that much older.
func AgeOwnCardForTest(r *Runtime, by time.Duration) error {
	r.own.mu.Lock()
	defer r.own.mu.Unlock()
	var mine myOwnCard
	raw, err := r.ownKV().Get([]byte("mine"))
	if err == nil {
		err = json.Unmarshal(raw, &mine)
	}
	if err != nil {
		return err
	}
	mine.At -= int64(by / time.Second)
	if raw, err = json.Marshal(mine); err != nil {
		return err
	}
	return r.ownKV().Put([]byte("mine"), raw)
}

// OwnCardForTest is the kept card of the device.
func OwnCardForTest(r *Runtime, device [32]byte) []byte {
	rec, _, _ := r.keptCardOf(device)
	return rec.Card
}

// KeepOwnCardForTest puts card in the place of the kept card of the device, whatever its number.
func KeepOwnCardForTest(r *Runtime, device [32]byte, card []byte) error {
	rec, _, ok := r.keptCardOf(device)
	if !ok {
		return ErrNoCard
	}
	rec.Card = card
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return r.ownKV().Put(cardKey(device), raw)
}

// AccountListForTest is the accepted list of the account; nil: none.
func AccountListForTest(r *Runtime) (*objects.DeviceList, error) { return r.accountList() }

// MailboxLimited exposes the rule of the receiver's long poll to the tests.
func MailboxLimited(bg Background) bool { return mailboxLimited(bg) }

// OwnSlotForTest is the name of the queue the other devices are to write into now.
func OwnSlotForTest(r *Runtime) string { return r.ownSlot() }

// DeliverOwnWireFromQueueForTest is DeliverOwnWireForTest of a letter that lay in the own queue of that name.
func DeliverOwnWireFromQueueForTest(r *Runtime, queue string, device [32]byte, metadata string) error {
	blob := []byte(queue + metadata)
	r.ownFetched(mailbox.RoleSpace, queue, blob)
	return r.ownWires(nil)(chat.Incoming{From: [32]byte(r.identity.NodeID), Device: device,
		Envelope: sha256.Sum256(blob), Message: &chatpb.PersonalMessageProto{Metadata: metadata}})
}

// HasSessionForTest says the session table holds a session with the device that has not ended.
func (r *Runtime) HasSessionForTest(id DeviceID) bool {
	for _, e := range r.table.Sessions() {
		if e.Peer.DeviceID != [32]byte(id) {
			continue
		}
		select {
		case <-e.Session.Done():
		default:
			return true
		}
	}
	return false
}

// HeldListForTest is the device list the card book holds of the account, nil: none.
func (r *Runtime) HeldListForTest(account NodeID) []byte {
	if dl := r.cardBook.DeviceList([32]byte(account)); dl != nil {
		return dl.Env.Raw
	}
	return nil
}

// PutReachForTest keeps a pass of a device, as one of its grants would.
func PutReachForTest(r *Runtime, account, device [32]byte, secret []byte, until time.Time) error {
	return r.reach.store.put(reachEntry{secret: secret, notAfter: until, node: account, device: device})
}

// ReachSecretForTest is the pass kept of a device, or nil.
func ReachSecretForTest(r *Runtime, device [32]byte) []byte { return r.reachSecret(device) }

// ContactWiresForTest counts the wires about contacts this device sent to its own devices.
func ContactWiresForTest(r *Runtime) int { return int(r.own.contactWires.Load()) }

// DeviceRevokedAtForTest says whether this node knows the device of the account as removed.
func DeviceRevokedAtForTest(r *Runtime, account, device [32]byte) bool {
	return r.cardBook.Revoked(account, device)
}

// LANListen is the listener the node opens on a marked network.
var LANListen = (*Runtime).lanListen

// BehindProxy puts a running node behind a proxy: the call route is relay from now on, whatever was chosen.
func BehindProxy(r *Runtime) {
	r.egress = &Egress{Proxy: "127.0.0.1:9"}
	r.SetCallRoute(route.Direct)
}

// LearnCard puts a card into the book, as opening a contact link does.
func LearnCard(r *Runtime, c *objects.Card) { _, _ = r.cards.book.Add(c) }

// LatestScope is the scope of the newest card held of a device.
func LatestScope(r *Runtime, d DeviceID) objects.Scope { return r.cards.Peer(d).Scope }

// LANRemember gives the take-over of lost paths a device that discovery had found at addr.
func LANRemember(r *Runtime, d DeviceID, addr netip.Addr) {
	r.lanFeature.Load().note(lan.Event{Kind: lan.EventDial, Device: lan.DeviceID(d), Addr: addr,
		Ports: []lan.PortSuite{{Suite: uint16(objects.SuiteNoise3), Port: 4101}}})
}

// LinkCardConn is the way the card of a short link is asked for.
func (r *Runtime) LinkCardConn(ctx context.Context, card *objects.Card) (mailbox.Conn, error) {
	return r.linkCardConn(ctx, card)
}

// LANOnOwnNetwork is the rule behind ViaLAN.
func LANOnOwnNetwork(r *Runtime, d DeviceID, at netip.Addr) bool {
	return r.lanFeature.Load().onOwnNetwork(d, at)
}

// LANHeard is a valid probe of the device: it is on the network, and nothing yet says where to dial it.
func LANHeard(r *Runtime, d DeviceID, addr netip.Addr) {
	r.lanFeature.Load().note(lan.Event{Kind: lan.EventNearbyOn, Device: lan.DeviceID(d), Addr: addr})
}

// OnDirectDialForTest is told every attempt to dial a card itself.
func (r *Runtime) OnDirectDialForTest(f func(*objects.Card)) { r.onDirectDial = f }

// OnCircuitForTest is told every circuit about to be asked of a relay, and whether it asks for addresses.
func (r *Runtime) OnCircuitForTest(f func(wantAddr bool)) { r.onCircuit = f }

// AnchorCardForTest is the card a circuit through the anchor of a link would use.
func (r *Runtime) AnchorCardForTest(ctx context.Context, a objects.Anchor) (*objects.Card, error) {
	return r.anchorCard(ctx, a)
}

// FetchAnchorCardForTest runs the fetch of the card of an anchor a link named.
func (r *Runtime) FetchAnchorCardForTest(ctx context.Context, a objects.Anchor) bool {
	return r.fetchAnchorCard(ctx, a)
}

// OnAnchorDialForTest is told every address of an anchor about to be dialed for its card.
func (r *Runtime) OnAnchorDialForTest(f func(BootstrapTarget)) {
	r.anchorDialHook = func(t BootstrapTarget) DialOpt { f(t); return DialOpt{} }
}

// DepositToAdmitForTest hands blob to the queue as the delivery does, after the queue was marked as an
// admission queue on the anchor of node ID anchor, the way OfferAdmit marks it.
func (r *Runtime) DepositToAdmitForTest(ctx context.Context, anchor, device [32]byte, queue [16]byte, blob []byte) error {
	if err := r.cfg.Store.Store(admitNS).Put([]byte(admitToKey+string(queue[:])), anchor[:]); err != nil {
		return err
	}
	return r.mailOut.DepositTo(ctx, chat.MailTarget{Relay: device, Queue: queue, NotAfter: r.clock.Now().Add(time.Hour)}, blob)
}
