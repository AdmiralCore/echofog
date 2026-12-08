package node

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"syscall"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/noise3"
	"github.com/echofog/echofog-core/internal/v2/carrier/sockbuf"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/lan"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/shape"
)

// A node without a listener of its own can still be reached on a network its user marked (auto-lan.md §5.3): while a
// network is marked its peer card carries the masking key of a LAN listener, and the listener runs only on the address
// the node has on a marked network.

type lanListener struct {
	l      carrier.Listener
	cancel context.CancelFunc
}

// listenerless says that the node's peer card names no noise3 listener.
func (r *Runtime) listenerless() bool {
	env, ok := r.cards.Own(objects.ScopePeer)
	if !ok {
		return false
	}
	card, err := objects.VerifyCard(env, r.clock.Now())
	return err == nil && lanBaseAddr(card) == nil
}

// setLANMask puts the LAN masking key into the peer card or takes it out, and tells the sessions of a change: those
// with a contact too, so that a network marked while connected is used without a reconnect (auto-lan.md §5.3).
func (r *Runtime) setLANMask(on bool, contacts func() []LANContact) {
	var key keys.AKey
	if on {
		key = r.cfg.Device.Masking().Public()
	}
	changed, err := r.cfg.Cards.SetLANMask(key)
	if err != nil {
		r.log.Warn("node: the LAN key in the card", "err", err)
		return
	}
	if !changed {
		return
	}
	card, err := r.cfg.Cards.Current(r.ctx, objects.ScopePeer)
	if err != nil {
		r.log.Warn("node: the peer card with the LAN key", "err", err)
		return
	}
	var devices []DeviceID
	for _, c := range contacts() {
		devices = append(devices, c.Device)
	}
	r.pushPeerCard(card.Envelope, devices...)
}

// syncListener makes the card and the listeners follow the switch and the networks. It runs after every tick.
func (l *LAN) syncListener() {
	l.noteOwnNetworks()
	l.lmu.Lock()
	defer l.lmu.Unlock()
	if l.stopped || !l.r.running() {
		return
	}
	st := l.settings()
	on := l.opt.Marked != nil && l.opt.Marked() && !st.Anonymous && !st.Strict && st.Mode != lan.ModeOff &&
		(st.Mode == lan.ModeOn || !st.Proxy) && l.r.listenerless()
	l.r.setLANMask(on, l.opt.Contacts)
	want := map[netip.Addr]bool{}
	if on {
		for _, ifc := range l.mgr.MarkedInterfaces() {
			a := ifc.Addr
			if a.Is6() && a.IsLinkLocalUnicast() {
				a = a.WithZone(ifc.Zone)
			}
			want[a] = true
		}
	}
	for a, ls := range l.listeners {
		if !want[a] {
			ls.cancel()
			_ = ls.l.Close()
			delete(l.listeners, a)
		}
	}
	if len(l.listeners) == 0 {
		l.r.lanPort.Store(0)
	}
	open := l.opt.Listen
	if open == nil {
		open = l.r.lanListen
	}
	for a := range want {
		if l.listeners[a] != nil {
			continue
		}
		// one port for all addresses: an ack names ports, not addresses
		lis, port, err := open(netip.AddrPortFrom(a, uint16(l.r.lanPort.Load())))
		if err != nil {
			l.r.log.Debug("node: the LAN listener did not open", "err", err)
			continue
		}
		ctx, cancel := context.WithCancel(l.r.ctx)
		if !l.r.track() {
			cancel()
			_ = lis.Close()
			return
		}
		go l.r.acceptLoop(ctx, lis)
		l.listeners[a] = &lanListener{l: lis, cancel: cancel}
		l.r.lanPort.Store(uint32(port))
	}
}

func (l *LAN) closeListeners() {
	l.lmu.Lock()
	defer l.lmu.Unlock()
	l.stopped = true
	for a, ls := range l.listeners {
		ls.cancel()
		_ = ls.l.Close()
		delete(l.listeners, a)
	}
	l.r.lanPort.Store(0)
}

// lanListen is the noise3 listener of a marked network.
func (r *Runtime) lanListen(at netip.AddrPort) (carrier.Listener, uint16, error) {
	var mk noise3.MaskKey
	if err := r.cfg.Device.Masking().WithPrivate(func(b []byte) error { copy(mk.Private[:], b); return nil }); err != nil {
		return nil, 0, err
	}
	profile, err := shape.Builtin(shape.IDDefaultUDP)
	if err != nil {
		return nil, 0, err
	}
	cfg := noise3.ListenerConfig{Keys: []noise3.MaskKey{mk}, Profile: profile,
		KV: r.cfg.Store.Store("v2/carrier/noise3/replay-lan"), LowPower: r.cfg.Profile.LowPower}
	var l *noise3.Listener
	if control := r.lanControl(); control == nil {
		l, err = noise3.Listen(at.String(), cfg)
	} else {
		l, err = listenBound(r.ctx, at, cfg, control)
	}
	if err != nil {
		return nil, 0, err
	}
	ua, ok := l.Addr().(*net.UDPAddr)
	if !ok {
		_ = l.Close()
		return nil, 0, fmt.Errorf("node: lan listener address %T", l.Addr())
	}
	return l, uint16(ua.Port), nil
}

// lanControl is Profile.BindLAN as the socket hook of net.Dialer and net.ListenConfig; nil without it.
func (r *Runtime) lanControl() func(string, string, syscall.RawConn) error {
	bind := r.cfg.Profile.BindLAN
	if bind == nil {
		return nil
	}
	return func(_, _ string, c syscall.RawConn) error {
		var berr error
		if err := c.Control(func(fd uintptr) { berr = bind(fd) }); err != nil {
			return err
		}
		return berr
	}
}

// listenBound is noise3.Listen over a socket that control saw before it was bound.
func listenBound(ctx context.Context, at netip.AddrPort, cfg noise3.ListenerConfig, control func(string, string, syscall.RawConn) error) (*noise3.Listener, error) {
	lc := net.ListenConfig{Control: control}
	pc, err := lc.ListenPacket(ctx, "udp", at.String())
	if err != nil {
		return nil, err
	}
	conn, ok := pc.(*net.UDPConn)
	if !ok {
		_ = pc.Close()
		return nil, fmt.Errorf("node: lan socket %T", pc)
	}
	sockbuf.Tune(conn)
	cfg.Conn = conn
	l, err := noise3.NewListener(cfg)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return l, nil
}

// lanTarget is the card and the address to dial a contact by on the local link: its noise3 address, or, for a node
// without a listener, one made of the LAN masking key of its card. The host and the port come from discovery.
func lanTarget(card *objects.Card) (*objects.Card, *pb.Addr) {
	if a := lanBaseAddr(card); a != nil {
		return card, a
	}
	m := card.Body.GetLanMask()
	if m == nil {
		return nil, nil
	}
	params, err := objects.Marshal(&pb.SuiteParams{Shape: &pb.ShapeProfile{Id: shape.IDDefaultUDP}})
	if err != nil {
		return nil, nil
	}
	c := *card
	c.Body = proto.Clone(card.Body).(*pb.NodeCard)
	c.Body.MaskKeys = []*pb.MaskKey{m}
	return &c, &pb.Addr{Suite: objects.SuiteNoise3, Mask: 1, Params: params}
}
