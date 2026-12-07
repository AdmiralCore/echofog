package node

import (
	"context"
	"net/http"
	"net/netip"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/pex"
	"github.com/echofog/echofog-core/internal/v2/service"
	"github.com/echofog/echofog-core/internal/v2/session"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// Identity is the local account/device pair a runtime acts as.
type Identity struct {
	NodeID   NodeID
	DeviceID DeviceID
	Account  keys.AKey
	Device   *identity.Device
	// Visibility is the card scope policy the builder was configured with (D37).
	Visibility cards.Visibility
}

// Clock is the node's corrected clock: Now already includes the learned offset, Offset is that
// correction (T3.8). *clock.Clock satisfies it.
type Clock interface {
	Now() time.Time
	Offset() time.Duration
}

// KV is one persistent namespace; store.Store(ns) returns it (T4.3).
type KV = store.KV

// CardSource is the node's card view for services: its own cards by scope, verified peer cards
// and the newest device lists of contacts.
type CardSource interface {
	// Own returns the current envelope of one of the node's own cards. A node without a cover
	// has no public card (D37).
	Own(scope objects.Scope) ([]byte, bool)
	// Peer returns the newest verified card of a device, or nil.
	Peer(device DeviceID) *objects.Card
	// Devices returns the newest verified device list of an account, or nil.
	Devices(node NodeID) *objects.DeviceList
}

// DialOpt changes one Session or Open call.
type DialOpt struct {
	// repair marks a dial that replaces a path of a session that lost its working path: its
	// failures inside the outage are not the H15 penalty signal and do not grow the backoff (T3.13).
	repair bool
	// ownAnchor marks a dial of an anchor the node receives mail on: the pauses of its carrier pairs
	// stay short (ownAnchorPause).
	ownAnchor bool
	// unproven binds an added path as one that carries nothing until it has proven itself (wire.md §8.6).
	unproven bool
	// space marks a dial by the group pass a member of a space published: a shared secret, dialed
	// with CONNECT.expect through a bound relay only.
	space bool
	// sharedSecret marks a dial by a secret of the reach store that others hold too (a link's).
	sharedSecret bool
	// oneRelay keeps a relayed dial to the first relay it would try: it sends one CONNECT.
	oneRelay bool
	// lanLink marks a dial of a neighbour on the local link: its socket goes through Profile.BindLAN.
	lanLink bool

	// Card is the verified peer card to dial. When nil the runtime takes the newest card of the
	// peer from its card book.
	Card *objects.Card
	// Carrier supplies the carrier directly (relay circuits, tests). It is used once.
	Carrier mux.Carrier
	// CarrierFunc supplies carriers; unlike Carrier it also survives the single suite retry
	// after REJECT{suite} (handshake.md §3.1).
	CarrierFunc func(ctx context.Context) (mux.Carrier, error)
	// Attempts override the carrier plan built from the card (carrier.Plan).
	Attempts []carrier.Attempt
	// Local overrides the main identity (throwaway XX, an identity for one exit).
	Local *session.LocalIdentity
	// AccessSecret is the 16-byte invitation or personal pass secret for XK to a hidden node
	// (handshake.md §5). It is copied for the duration of the handshake.
	AccessSecret []byte
	// MeetSecret is the meeting secret of the peer's account: a relayed dial then names the ID of
	// that secret instead of the pass's, with CONNECT.expect, and goes by Anchors first. The pass
	// still opens the handshake.
	MeetSecret []byte
	// Anchors are the relays of the peer's anchors/1 object, verified by the caller. This node needs
	// no session with them: it dials one when it tries it. Used with MeetSecret only.
	Anchors []objects.Anchor
	// Epoch is the exit access generation carried by the exit's link (services.md §7): the exit
	// refuses a tunnel of another generation. Nil means generation 0. Only ExitClient uses it.
	Epoch []byte
	// ExpectedDeviceID sets the rid binding of an XX handshake without a card.
	ExpectedDeviceID *DeviceID
	// CarrierCard is a shell card that carries only the masking key of a bootstrap list entry. It
	// is set by DialBootstrap; the handshake then runs XX because it gets no card (T5.5).
	CarrierCard *objects.Card
	// PathKind is the kind of the carrier created by this call: direct (default) or relay
	// (wire.md §8). Relay suites are T6.1; tests and relay circuits pass PathRelay here.
	PathKind mux.PathKind
	// ViaRelay skips the direct carrier plan and reaches the peer through a relay the node already
	// holds a session with (T6.2). Without it a relay is the fallback after the direct plan fails.
	ViaRelay bool
	// Probe makes a direct dial that the country policy would forbid, limited to the probe budget of
	// the rule and to TCP suites: a reachability check, never a session to carry traffic (T6.4).
	Probe bool
	// Explicit marks a dial to a peer the user named itself: an invitation or contact link, or an
	// entry line the user added. The country policy does not filter it: the user asked for this
	// carrier, and the unknown row would otherwise cut, for example, the noise3 listener of the
	// link (T6.4c). Automatic dials (the official list, DHT, PEX) stay under the policy.
	Explicit bool
	// EntryNode marks a dial of a node the user's own entry list names (T5.5). A carrier pair that
	// held such a session is backed off only briefly after it drops.
	EntryNode bool
	// ListEntry marks a dial of an entry of any list: the built-in one, the configured one or one that
	// came with a link. Until the node has had a session, a lost try of it is paused only briefly.
	ListEntry bool
	// Timers replaces mux session timers of a session this call dials (session.WithTimers); zero
	// fields keep the defaults. A session that exists already is taken as it is.
	Timers mux.Timers
	// relayHop marks the dial of a relay to go through, dhtNode that of a node the node's own DHT found.
	relayHop bool
	dhtNode  bool
	// hidden marks a relayed dial that must not tie this node to the peer: no addresses are asked
	// or punched, and the peer's node is not the relay.
	hidden bool
}

// PeerStore is Host.Peers(): the new/tried candidate table of pex/2 (services.md §3). A candidate
// received in a PEX answer enters the new table; a device reached in a working session moves to
// tried and may become a guard. The tables persist in the store.
type PeerStore = *pex.Store

// Host is what services see (02-architecture §3.1). The final shape is fixed by T3.7a: the DHT,
// PEX and access stores are added by T5.x, T5.4 and T3.6 over the same runtime, not guessed here.
type Host interface {
	Self() Identity
	Cards() CardSource
	Devices(ctx context.Context, node NodeID) ([]DeviceID, error)
	Session(ctx context.Context, peer DeviceID, opt DialOpt) (Peer, *mux.Session, error)
	Open(ctx context.Context, peer DeviceID, service uint64, opt DialOpt) (Peer, *mux.Stream, error)
	Register(spec service.Spec, h Handler)
	Datagrams(types ...uint64) DatagramPort
	Peers() PeerStore
	// DHT is the lookup and publishing client of dht/2 (T5.2).
	DHT() *dht.Client
	Store(ns string) KV
	Clock() Clock
	Country(netip.Addr) (string, bool)
	HTTP() *http.Client
	Profile() Profile
	Events() EventSink
}
