package node

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"net/netip"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/lan"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// LANContact is a mutual contact device the app offers to the nearby-contacts feature
// (docs/protocol/v2/auto-lan.md §2, §4.5). The hs keys come from the card book and are used only
// when a completed handshake bound them to the device.
type LANContact struct {
	Device DeviceID
	// Active orders the beacon set when it holds more than lan.MaxDevices.
	Active time.Time
	// Muted devices are not beaconed or answered.
	Muted bool
}

// LANOptions configures StartLAN.
type LANOptions struct {
	// Contacts lists the mutual, unblocked contact devices.
	Contacts func() []LANContact
	// Settings returns the switch and the modes of auto-lan.md §8, read on every tick.
	Settings func() lan.Settings
	// Transport opens sockets; nil uses the real UDP transport.
	Transport lan.Transport
	// Own says whether the user marked the network with this identifier as their own (§8).
	Own func(netID string) bool
	// Sink receives lan.nearby events (no address, port, tag or nonce).
	Sink func(lan.PublicEvent)
	// OnState receives state changes (on, off, locked, unavailable).
	OnState func(lan.State)
	// Marked says whether the user has marked any network at all: the peer card of a node without a listener carries
	// the LAN masking key only then (auto-lan.md §5.3). nil: never.
	Marked func() bool
	// Listen opens the LAN listener on an address of a marked network; port 0 asks for any port. It returns the port
	// in use. nil opens a noise3 listener.
	Listen func(at netip.AddrPort) (carrier.Listener, uint16, error)
}

// LAN is a running nearby-contacts feature.
type LAN struct {
	r      *Runtime
	eng    *lan.Engine
	mgr    *lan.Manager
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
	// near is where the devices on this network answered from (lan_takeover.go).
	nearMu sync.Mutex
	near   map[DeviceID]*lanNear
	// ownNets are the prefixes of the marked networks as of the last tick (via.go), under nearMu.
	ownNets []netip.Prefix

	opt      LANOptions
	settings func() lan.Settings

	tick      sync.Mutex // a Poke and Stop do not overlap: a late Poke must not open sockets again
	lmu       sync.Mutex
	listeners map[netip.Addr]*lanListener // §5.3, by local address
	stopped   bool
}

// lanKeys exposes the device's Noise static key to the feature without handing out its bytes.
type lanKeys struct{ r *Runtime }

func (k lanKeys) Publics() [][]byte {
	if k.r.cfg.Device == nil {
		return nil
	}
	return [][]byte{k.r.cfg.Device.Handshake().Public().Key()}
}

func (k lanKeys) DH(own, peer []byte) ([]byte, error) {
	hs := k.r.cfg.Device.Handshake()
	if string(hs.Public().Key()) != string(own) {
		return nil, errors.New("node: lan: unknown own key")
	}
	pk, err := ecdh.X25519().NewPublicKey(peer)
	if err != nil {
		return nil, err
	}
	var out []byte
	err = hs.WithPrivate(func(priv []byte) error {
		sk, err := ecdh.X25519().NewPrivateKey(priv)
		if err != nil {
			return err
		}
		out, err = sk.ECDH(pk)
		return err
	})
	return out, err
}

// lanDirectory turns contact devices into pair-key inputs: the current and the previous hs key of
// the newest card, each only when the handshake bound it to the device (auto-lan.md §3.2).
type lanDirectory struct {
	r        *Runtime
	contacts func() []LANContact
}

// Version changes every 5 seconds: the directory reads storage (cards, bindings), so the engine asks for the
// devices only when the version or the epoch moved (auto-lan.md §7.3).
func (d lanDirectory) Version() uint64 { return uint64(time.Now().Unix() / 5) }

func (d lanDirectory) Devices() []lan.Device {
	var out []lan.Device
	for _, c := range d.contacts() {
		card := d.r.cards.Peer(c.Device)
		if card == nil || len(card.HsKey) == 0 {
			continue
		}
		cands := [][]byte{card.HsKey.Key()}
		if ph := card.Body.GetPrevHs(); ph != nil && len(ph.GetKey()) > 1 {
			cands = append(cands, ph.GetKey()[1:])
		}
		var hs [][]byte
		for _, k := range cands {
			if dev, ok, err := d.r.bindings.Lookup(k); err == nil && ok && dev == [32]byte(c.Device) {
				hs = append(hs, k)
			}
		}
		if len(hs) == 0 {
			continue
		}
		out = append(out, lan.Device{ID: lan.DeviceID(c.Device), HS: hs, Active: c.Active, Muted: c.Muted})
	}
	return out
}

// StartLAN starts the nearby-contacts feature. Nothing is opened until the switch allows it (§8).
// The caller stops it with Stop.
func (r *Runtime) StartLAN(opt LANOptions) (*LAN, error) {
	if opt.Contacts == nil || opt.Settings == nil {
		return nil, errors.New("node: lan: contacts and settings are required")
	}
	tr := opt.Transport
	if tr == nil {
		tr = lan.NetTransport{}
	}
	eng, err := lan.NewEngine(lan.Config{
		Self:      lan.DeviceID(r.cfg.Device.ID()),
		Directory: lanDirectory{r: r, contacts: opt.Contacts},
		Keys:      lanKeys{r: r},
		Env:       lan.Env{Now: r.clock.Now, Rand: rand.Reader},
		Ports:     r.lanPorts,
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	l := &LAN{r: r, eng: eng, cancel: cancel, done: make(chan struct{}), opt: opt, listeners: map[netip.Addr]*lanListener{}}
	l.settings = func() lan.Settings {
		st := opt.Settings()
		st.Strict = st.Strict || r.RelayOnlyChosen()
		if r.cfg.Profile.LowPower { // saving power: no beacon, listener or dial; paths that live stay
			st.Mode = lan.ModeOff
		}
		return st
	}
	l.mgr = lan.NewManager(lan.ManagerConfig{
		Engine: eng, Transport: tr, Settings: l.settings, Own: opt.Own, OnState: opt.OnState,
		Sink: func(ev lan.Event) {
			if pe, ok := lan.ToPublic(ev); ok && opt.Sink != nil {
				opt.Sink(pe)
			}
			l.note(ev)
			if ev.Kind == lan.EventDial {
				go r.lanDial(ctx, ev, l.dialAllowed(l.settings))
			}
		},
	})
	r.lanFeature.Store(l)
	go l.loop(ctx)
	go l.takeOver(ctx, l.dialAllowed(l.settings))
	return l, nil
}

func (l *LAN) loop(ctx context.Context) {
	defer close(l.done)
	start := time.Now()
	for {
		l.mgr.Tick()
		l.syncListener()
		wait := lan.Interval(rand.Reader, time.Since(start) < 60*time.Second)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// dialAllowed says whether the switch still allows a dial: a queued dial must not leave after a flip to a
// hard-off mode or after the sockets closed (§8).
func (l *LAN) dialAllowed(settings func() lan.Settings) func() bool {
	return func() bool {
		st := settings()
		return !st.Anonymous && !st.Strict && st.Mode != lan.ModeOff && l.mgr.State().State == "on"
	}
}

// Networks lists the identifiers of the networks this computer is on now (auto-lan.md §8).
func (l *LAN) Networks() []string { return l.mgr.Networks() }

// Poke runs a tick now. The app calls it when a setting or the contact list changed.
func (l *LAN) Poke() {
	l.tick.Lock()
	defer l.tick.Unlock()
	if l.stopped {
		return
	}
	l.mgr.Poke()
	l.syncListener()
}

// Stats returns the drop and traffic counters: no address, tag, nonce or contact (auto-lan.md §7.3).
func (l *LAN) Stats() lan.Stats { return l.eng.Stats() }

// State reports the state of the feature (§8.1).
func (l *LAN) State() lan.State { return l.mgr.State() }

// Stop closes every socket and wipes the keys.
func (l *LAN) Stop() {
	l.once.Do(func() {
		l.cancel()
		<-l.done
		l.r.lanFeature.CompareAndSwap(l, nil)
		l.tick.Lock()
		defer l.tick.Unlock()
		l.closeListeners()
		l.mgr.Close()
		l.eng.Close()
	})
}

// lanPorts are the listener ports an ack announces (§4.3): the noise3 listeners of the node.
func (r *Runtime) lanPorts() []lan.PortSuite {
	env, ok := r.cards.Own(objects.ScopePeer)
	if !ok {
		return nil
	}
	card, err := objects.VerifyCard(env, r.clock.Now())
	if err != nil {
		return nil
	}
	var out []lan.PortSuite
	if p := r.lanPort.Load(); p != 0 {
		out = append(out, lan.PortSuite{Suite: uint16(objects.SuiteNoise3), Port: uint16(p)})
	}
	for _, a := range card.Addrs() {
		if a.GetSuite() == objects.SuiteNoise3 && a.GetPort() > 0 && a.GetPort() < 65536 {
			out = append(out, lan.PortSuite{Suite: uint16(a.GetSuite()), Port: uint16(a.GetPort())})
		}
	}
	return out
}

// lanDial dials the contact over the local address a valid ack named: the ordinary handshake with
// the stored card, only the endpoint replaced (auto-lan.md §5.2). It tries the first port and,
// only after it failed, the next ones.
func (r *Runtime) lanDial(ctx context.Context, ev lan.Event, allowed func() bool) {
	if ev.Delay > 0 {
		t := time.NewTimer(ev.Delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
	peer := DeviceID(ev.Device)
	if !allowed() {
		return
	}
	if r.hasPath(peer) {
		return // already connected, over any path
	}
	card := r.lanCard(peer)
	if card == nil {
		return
	}
	r.lanDialCard(ctx, ev, card, allowed)
}

// lanCard is the card to dial a contact by on the local link.
func (r *Runtime) lanCard(peer DeviceID) *objects.Card {
	card := r.cards.Peer(peer)
	if card == nil {
		return nil
	}
	// the LAN key is in the peer card only: an invitation or public card issued later has nothing to dial with here
	if lanBaseAddr(card) == nil && card.Body.GetLanMask() == nil {
		if p := r.cards.book.Get([32]byte(peer), objects.ScopePeer, nil); p != nil {
			card = p
		}
	}
	return card
}

// lanDialCard dials card over the endpoint of ev.
func (r *Runtime) lanDialCard(ctx context.Context, ev lan.Event, card *objects.Card, allowed func() bool) {
	peer := DeviceID(ev.Device)
	r.lanEndpoints(ctx, ev, card, allowed, func(dctx context.Context, opt DialOpt) error {
		// a session that lost every path is replaced, not taken for the way to the peer
		_, _, err := r.establishedReplacing(dctx, peer, opt, r.liveMainSession(peer))
		return err
	})
}

// lanAddPath binds one more path to a live session over the endpoint of ev (auto-lan.md §5.4). The path carries
// nothing until it is proven (wire.md §8.6), and a failure of it costs the carrier pair no pause: the take-over of a
// dead session needs the same address.
func (r *Runtime) lanAddPath(ctx context.Context, ev lan.Event, est *session.Established, allowed func() bool) {
	card := r.lanCard(DeviceID(ev.Device))
	if card == nil || !allowed() {
		return
	}
	r.lanEndpoints(ctx, ev, card, allowed, func(dctx context.Context, opt DialOpt) error {
		opt.PathKind, opt.unproven, opt.repair = mux.PathDirect, true, true
		id, err := r.addPathTo(dctx, est, opt, false)
		if err == nil && r.RelayOnlyChosen() { // chosen while this was being dialed
			_ = est.Session.AbandonPath(id, 0)
		}
		return err
	})
}

// lanEndpoints dials the ports ev names with the stored card until one of them works.
func (r *Runtime) lanEndpoints(ctx context.Context, ev lan.Event, card *objects.Card, allowed func() bool, dial func(context.Context, DialOpt) error) {
	card, base := lanTarget(card)
	if base == nil {
		return
	}
	host := ev.Addr.String()
	if ev.Zone != "" && ev.Addr.Is6() && ev.Addr.IsLinkLocalUnicast() {
		host += "%" + ev.Zone
	}
	for _, p := range ev.Ports {
		if p.Suite != uint16(objects.SuiteNoise3) {
			continue
		}
		if !allowed() {
			return
		}
		a := &pb.Addr{Suite: base.GetSuite(), Host: host, Port: uint32(p.Port), Mask: base.GetMask(), Params: base.GetParams(), Flags: base.GetFlags()}
		dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := dial(dctx, DialOpt{
			Card:     card,
			Attempts: []carrier.Attempt{{Kind: carrier.AttemptCarrier, Suite: objects.SuiteNoise3, Addr: a}},
			// The address answered with a valid ack on the node's own link: it is not "foreign", and a node
			// without internet has no country at all, so the country policy must not cut it (auto-lan.md §5.2).
			Explicit: true,
			lanLink:  true,
		})
		cancel()
		if err == nil {
			return
		}
	}
}

// lanBaseAddr is the contact's noise3 address in its card: the endpoint changes, the masking key
// and the parameters stay.
func lanBaseAddr(card *objects.Card) *pb.Addr {
	for _, a := range card.Addrs() {
		if a.GetSuite() == objects.SuiteNoise3 {
			return a
		}
	}
	return nil
}
