package node

// The punch socket: what a node without a listener punches from (services.md §6.4, "the punch
// socket"). It is a noise3 endpoint and no listener of the node: a random port with a masking key of
// its own, in no card and in no record. It looks at an Init only from an address that an attempt is
// running against, and what it accepts may only add a path to a live session with the peer of that
// attempt. Its key and its addresses leave in PUNCH_OFFER, inside the end-to-end session.

import (
	"context"
	crand "crypto/rand"
	"net"
	"net/netip"
	"sync"
	"time"

	"golang.org/x/crypto/curve25519"

	"github.com/echofog/echofog-core/internal/v2/carrier/noise3"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/portmap"
	"github.com/echofog/echofog-core/internal/v2/punch"
)

const (
	// socketAdmitFor is how long after a datagram of an attempt to an address an Init from it is
	// looked at: the attempt and the way back.
	socketAdmitFor = punch.AttemptTime + 2*time.Second
	// socketSweepEvery is how often a node asks whether its sockets may stay open.
	socketSweepEvery = time.Second
	// socketLease is the lifetime asked of the router for the forwarded port: short, so that a node
	// that vanishes does not leave it open for long.
	socketLease = 10 * time.Minute
	// maxLANCandidates is how many private addresses go into an offer.
	maxLANCandidates = 2
	// maxSocketBinds bounds the carriers waiting for their PATH_BIND at once.
	maxSocketBinds = 8
)

// PunchSocket is the PunchNetwork of a node without a listener.
type PunchSocket struct {
	// MapPort asks the home router to forward the port of the socket (UPnP, NAT-PMP, PCP). The
	// forwarded address goes into PUNCH_OFFER only.
	MapPort bool
	// Listen opens the socket (tests). Nil: UDP on a random port.
	Listen func() (net.PacketConn, error)
	// LocalAddrs are the private addresses offered behind one NAT. Nil: those of the interfaces.
	LocalAddrs func() []netip.Addr

	mu       sync.Mutex
	rt       *Runtime
	cur      *punchSock   // where new attempts go; nil until one needs it
	retired  []*punchSock // kept for the paths they still carry
	sweeping bool
	closed   bool
	binds    chan struct{}
}

// punchSock is one socket with its key.
type punchSock struct {
	l    *noise3.Listener
	mask []byte // the public key, 33 bytes
	port uint16
	pm   *portmap.Manager // nil: the port is not forwarded

	mu    sync.Mutex
	admit map[netip.Addr]map[DeviceID]time.Time // the attempts running against an address
	paths map[mux.Carrier]DeviceID
	told  map[DeviceID]bool // the peers that were told the port and the key
}

var _ PunchNetwork = (*PunchSocket)(nil)

func (p *PunchSocket) bind(r *Runtime) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rt, p.closed, p.binds = r, false, make(chan struct{}, maxSocketBinds)
}

// Ready says whether the node may ever punch from this socket. Behind a proxy, beside a dialer of
// the application and in anonymous mode it never does: a datagram would show the address.
func (p *PunchSocket) Ready() bool {
	p.mu.Lock()
	r, closed := p.rt, p.closed
	p.mu.Unlock()
	return r != nil && !closed && r.egress == nil && r.cfg.DialContext == nil &&
		r.cfg.Cards.Visibility() != cards.Anonymous
}

// Net implements PunchNetwork.
func (p *PunchSocket) Net(peer DeviceID, _ punch.Role) punch.Net {
	return &socketNet{p: p, peer: peer}
}

// open returns the socket of new attempts, making it when there is none. Nil: the node may not punch
// now.
func (p *PunchSocket) open() *punchSock {
	p.mu.Lock()
	r := p.rt
	p.mu.Unlock()
	// asked without the lock: the conditions ask Ready
	if r == nil || !r.directOwn() {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	if p.cur != nil {
		return p.cur
	}
	s, err := p.newSock(r)
	if err != nil {
		r.log.Warn("node: punch socket", "err", err)
		return nil
	}
	if !r.track() {
		s.close()
		return nil
	}
	go func() {
		defer r.wg.Done()
		p.accept(r, s)
	}()
	if !p.sweeping && r.track() {
		p.sweeping = true
		go func() {
			defer r.wg.Done()
			p.sweep(r)
		}()
	}
	p.cur = s
	return s
}

func (p *PunchSocket) newSock(r *Runtime) (*punchSock, error) {
	var conn net.PacketConn
	var err error
	if p.Listen != nil {
		conn, err = p.Listen()
	} else {
		conn, err = net.ListenUDP("udp", &net.UDPAddr{})
	}
	if err != nil {
		return nil, err
	}
	var key noise3.MaskKey
	if _, err := crand.Read(key.Private[:]); err != nil {
		_ = conn.Close()
		return nil, err
	}
	pub, err := curve25519.X25519(key.Private[:], curve25519.Basepoint)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	s := &punchSock{mask: keys.New(keys.X25519, pub), admit: map[netip.Addr]map[DeviceID]time.Time{},
		paths: map[mux.Carrier]DeviceID{}, told: map[DeviceID]bool{}}
	s.l, err = noise3.NewListener(noise3.ListenerConfig{Conn: conn, Keys: []noise3.MaskKey{key},
		LowPower: r.cfg.Profile.LowPower, Admit: func(a netip.Addr) bool { return len(s.expected(a)) > 0 }})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	ua, ok := s.l.Addr().(*net.UDPAddr)
	if !ok {
		s.close()
		return nil, ErrConfig
	}
	s.port = uint16(ua.Port)
	if p.MapPort && !ua.IP.IsLoopback() {
		cfg := r.cfg.PortMap
		cfg.Enabled = true
		if cfg.Clock == nil {
			cfg.Clock = r.carrierClock
		}
		if cfg.Lifetime == 0 {
			cfg.Lifetime = socketLease
		}
		cfg.OnChange = nil
		s.pm = portmap.New(cfg)
		if err := s.pm.Add(portmap.UDP, s.port); err != nil {
			r.log.Warn("node: forwarding the punch port", "err", err)
		}
	}
	return s, nil
}

// close ends the socket, the paths on it and the forwarding of its port.
func (s *punchSock) close() {
	if s.pm != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.pm.Close(ctx)
	}
	s.mu.Lock()
	paths := make([]mux.Carrier, 0, len(s.paths))
	for c := range s.paths {
		paths = append(paths, c)
	}
	s.mu.Unlock()
	for _, c := range paths {
		_ = c.Close()
	}
	_ = s.l.Close()
}

// tell notes that a peer learns the port and the key of the socket.
func (s *punchSock) tell(peer DeviceID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.told[peer] = true
}

// expect opens the socket to Inits from an address for one attempt with a peer.
func (s *punchSock) expect(a netip.Addr, peer DeviceID, until time.Time) {
	a = a.Unmap()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.admit[a] == nil {
		s.admit[a] = map[DeviceID]time.Time{}
	}
	s.admit[a][peer] = until
}

// expected lists the peers an attempt runs with against an address now.
func (s *punchSock) expected(a netip.Addr) map[DeviceID]bool {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	var out map[DeviceID]bool
	for peer, until := range s.admit[a.Unmap()] {
		if now.After(until) {
			delete(s.admit[a.Unmap()], peer)
			continue
		}
		if out == nil {
			out = map[DeviceID]bool{}
		}
		out[peer] = true
	}
	return out
}

// keep notes a path of the socket until its carrier ends.
func (s *punchSock) keep(r *Runtime, c mux.Carrier, peer DeviceID) {
	s.mu.Lock()
	s.paths[c] = peer
	s.mu.Unlock()
	if !r.track() {
		return
	}
	go func() {
		defer r.wg.Done()
		select {
		case <-c.Done():
		case <-r.ctx.Done():
		}
		s.mu.Lock()
		delete(s.paths, c)
		s.mu.Unlock()
	}()
}

// accept takes the carriers of the socket. This is its own accept path: no handshake ever runs here.
func (p *PunchSocket) accept(r *Runtime, s *punchSock) {
	for {
		c, err := s.l.Accept(r.ctx)
		if err != nil {
			return
		}
		select {
		case p.binds <- struct{}{}:
		default:
			_ = c.Close()
			continue
		}
		if !r.track() {
			<-p.binds
			_ = c.Close()
			return
		}
		go func() {
			defer r.wg.Done()
			defer func() { <-p.binds }()
			s.take(r, c)
		}()
	}
}

// take binds an accepted carrier to the session its PATH_BIND names, if that is a live session with
// a peer of an attempt running against the carrier's address. Anything else closes it silently.
func (s *punchSock) take(r *Runtime, c mux.Carrier) {
	ra, ok := c.(interface{ RemoteAddr() net.Addr })
	if !ok || ra.RemoteAddr() == nil {
		_ = c.Close()
		return
	}
	from, err := netip.ParseAddrPort(ra.RemoteAddr().String())
	if err != nil {
		_ = c.Close()
		return
	}
	peers := s.expected(from.Addr())
	if len(peers) == 0 {
		_ = c.Close()
		return
	}
	var peer DeviceID
	_, err = r.binder.AcceptPath(r.ctx, mux.NewGuard(c), mux.PathDirect, mux.BindOptions{
		Unproven: true,
		Allow: func(sid [16]byte) bool {
			est := r.sessionBySID(sid)
			if est == nil || est.Peer == nil || !peers[DeviceID(est.Peer.DeviceID)] || !r.mayKeepPunched(DeviceID(est.Peer.DeviceID)) {
				return false
			}
			peer = DeviceID(est.Peer.DeviceID)
			return true
		},
	})
	if err != nil {
		_ = c.Close()
		return
	}
	s.keep(r, c, peer)
}

// sweep closes the sockets when the node's own conditions no longer hold, and the paths of a peer
// that may no longer learn its address; new attempts then get a new socket, with a new port and key,
// and the old one stays for the paths of the others until they end.
func (p *PunchSocket) sweep(r *Runtime) {
	t := time.NewTicker(socketSweepEvery)
	defer t.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-t.C:
		}
		if !r.directOwn() {
			p.closeAll()
			continue
		}
		p.mu.Lock()
		socks := append([]*punchSock(nil), p.retired...)
		cur := p.cur
		p.mu.Unlock()
		if cur != nil {
			socks = append(socks, cur)
		}
		for _, s := range socks {
			s.mu.Lock()
			held := map[mux.Carrier]DeviceID{}
			for c, peer := range s.paths {
				held[c] = peer
			}
			told := make([]DeviceID, 0, len(s.told))
			for peer := range s.told {
				told = append(told, peer)
			}
			s.mu.Unlock()
			// who knows the port and the key decides, not what paths are left: the other end may
			// have closed the path already
			for _, peer := range told {
				if r.mayKeepPunched(peer) {
					continue
				}
				p.retire(s)
				for c, at := range held {
					if at == peer {
						_ = c.Close()
					}
				}
			}
		}
		p.dropIdleRetired()
	}
}

func (p *PunchSocket) retire(s *punchSock) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cur == s {
		p.cur = nil
		p.retired = append(p.retired, s)
	}
}

func (p *PunchSocket) dropIdleRetired() {
	var gone []*punchSock
	p.mu.Lock()
	rest := p.retired[:0]
	for _, s := range p.retired {
		s.mu.Lock()
		idle := len(s.paths) == 0
		s.mu.Unlock()
		if idle {
			gone = append(gone, s)
		} else {
			rest = append(rest, s)
		}
	}
	p.retired = rest
	p.mu.Unlock()
	for _, s := range gone {
		s.close()
	}
}

func (p *PunchSocket) closeAll() {
	p.mu.Lock()
	socks := p.retired
	if p.cur != nil {
		socks = append(socks, p.cur)
	}
	p.cur, p.retired = nil, nil
	p.mu.Unlock()
	for _, s := range socks {
		s.close()
	}
}

// shutdown closes everything for good: the runtime stops.
func (p *PunchSocket) shutdown() {
	p.mu.Lock()
	p.closed, p.sweeping = true, false
	p.mu.Unlock()
	p.closeAll()
}

// socketNet is the datagram side of one session on the punch socket.
type socketNet struct {
	p    *PunchSocket
	peer DeviceID

	mu   sync.Mutex
	mask *[32]byte // the key of the peer's newest offer
}

var _ punch.Keyed = (*socketNet)(nil)

// OwnAddrs implements punch.Net.
func (n *socketNet) OwnAddrs() []netip.AddrPort {
	s := n.p.open()
	if s == nil {
		return nil
	}
	s.tell(n.peer)
	var mapped []netip.AddrPort
	if s.pm != nil {
		for _, m := range s.pm.Mappings() {
			if m.Proto == portmap.UDP && m.Internal == s.port {
				mapped = append(mapped, m.External)
			}
		}
	}
	return n.p.rt.socketCandidates(n.peer, s.port, mapped, n.p.localAddrs)
}

// Mask implements punch.Keyed.
func (n *socketNet) Mask() []byte {
	n.p.mu.Lock()
	defer n.p.mu.Unlock()
	if n.p.cur == nil {
		return nil
	}
	return n.p.cur.mask
}

// SetPeerMask implements punch.Keyed.
func (n *socketNet) SetPeerMask(mask []byte) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.mask = peerMask(mask)
}

// peerMask is the x25519 key of an offered mask; nil for anything else.
func peerMask(b []byte) *[32]byte {
	k, err := keys.ParseKind(b, keys.X25519)
	if err != nil {
		return nil
	}
	var out [32]byte
	copy(out[:], k.Key())
	return &out
}

// SendJunk implements punch.Net. The datagram opens this end's NAT towards the address, and the
// socket to Inits from it for the time of the attempt.
func (n *socketNet) SendJunk(to netip.AddrPort, b []byte) error {
	s := n.p.open()
	if s == nil {
		return ErrNoRoute
	}
	s.expect(to.Addr(), n.peer, time.Now().Add(socketAdmitFor))
	return s.l.SendRaw(to, b)
}

// Dial implements punch.Net.
func (n *socketNet) Dial(ctx context.Context, targets []netip.AddrPort, budget int) (mux.Carrier, error) {
	s := n.p.open()
	if s == nil {
		return nil, ErrNoRoute
	}
	n.mu.Lock()
	mask := n.mask
	n.mu.Unlock()
	r := n.p.rt
	c, err := (&noise3.PunchNet{Listener: s.l, Mask: mask, Card: r.peerCard(n.peer),
		Dialer: noise3.DialerConfig{LowPower: r.cfg.Profile.LowPower}}).Dial(ctx, targets, budget)
	if err != nil {
		return nil, err
	}
	s.keep(r, c, n.peer)
	return c, nil
}
