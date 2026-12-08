package node_test

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"net/netip"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/noise3"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// ---- a UDP network in memory

type memNet struct {
	mu    sync.Mutex
	socks map[netip.AddrPort]*memSock
}

type memDgram struct {
	b    []byte
	from netip.AddrPort
}

type memSock struct {
	n      *memNet
	addr   netip.AddrPort
	in     chan memDgram
	done   chan struct{}
	once   sync.Once
	sentTo sync.Map // netip.Addr: where it has sent
}

func newMemNet() *memNet { return &memNet{socks: map[netip.AddrPort]*memSock{}} }

func (n *memNet) listen(a netip.AddrPort) *memSock {
	s := &memSock{n: n, addr: a, in: make(chan memDgram, 1024), done: make(chan struct{})}
	n.mu.Lock()
	n.socks[a] = s
	n.mu.Unlock()
	return s
}

func (n *memNet) open() []netip.AddrPort {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []netip.AddrPort
	for a := range n.socks {
		out = append(out, a)
	}
	return out
}

func (s *memSock) ReadFrom(p []byte) (int, net.Addr, error) {
	select {
	case d := <-s.in:
		return copy(p, d.b), net.UDPAddrFromAddrPort(d.from), nil
	case <-s.done:
		return 0, nil, net.ErrClosed
	}
}

func (s *memSock) WriteTo(p []byte, to net.Addr) (int, error) {
	select {
	case <-s.done:
		return 0, net.ErrClosed
	default:
	}
	ap := to.(*net.UDPAddr).AddrPort()
	s.sentTo.Store(ap.Addr().Unmap(), true)
	s.n.mu.Lock()
	dst := s.n.socks[netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())]
	s.n.mu.Unlock()
	if dst != nil {
		select {
		case dst.in <- memDgram{append([]byte(nil), p...), s.addr}:
		default:
		}
	}
	return len(p), nil
}

func (s *memSock) Close() error {
	s.once.Do(func() {
		close(s.done)
		s.n.mu.Lock()
		delete(s.n.socks, s.addr)
		s.n.mu.Unlock()
	})
	return nil
}

func (s *memSock) LocalAddr() net.Addr              { return net.UDPAddrFromAddrPort(s.addr) }
func (s *memSock) SetDeadline(time.Time) error      { return nil }
func (s *memSock) SetReadDeadline(time.Time) error  { return nil }
func (s *memSock) SetWriteDeadline(time.Time) error { return os.ErrNoDeadline }

// ---- two nodes with punch sockets and a relay between them

type socketWorld struct {
	*relayWorld
	udp          *memNet
	pa, pb       *node.PunchSocket
	opened       [2]atomic.Int64 // sockets A and B opened
	mayLearn     atomic.Bool
	aSeen, bSeen netip.AddrPort
}

func newSocketWorld(t *testing.T, mutA, mutB func(*node.Config)) *socketWorld {
	t.Helper()
	return newSocketWorldAs(t, cards.Visible, mutA, mutB)
}

// newSocketWorldAs is newSocketWorld with a visibility of A's own.
func newSocketWorldAs(t *testing.T, visA cards.Visibility, mutA, mutB func(*node.Config)) *socketWorld {
	t.Helper()
	w := &socketWorld{udp: newMemNet(),
		aSeen: netip.MustParseAddrPort("8.8.4.4:50000"), bSeen: netip.MustParseAddrPort("9.9.9.9:61000")}
	w.mayLearn.Store(true)
	rSeen := netip.MustParseAddrPort("1.1.1.1:443")
	side := func(i int, seen netip.AddrPort, ps **node.PunchSocket, mut func(*node.Config)) func(*node.Config) {
		return func(c *node.Config) {
			var port atomic.Uint32
			port.Store(uint32(40000 + 100*i))
			*ps = &node.PunchSocket{Listen: func() (net.PacketConn, error) {
				w.opened[i].Add(1)
				return w.udp.listen(netip.AddrPortFrom(seen.Addr(), uint16(port.Add(1)))), nil
			}}
			c.PunchNet = *ps
			c.Features = node.AppFeatures()
			c.Direct.Peer = func([32]byte) bool { return w.mayLearn.Load() }
			c.Country = func(netip.Addr) (string, bool) { return "ZZ", true }
			c.Profile.PathMigration = true
			c.Profile.LocalAddrs = func() []netip.Addr { return []netip.Addr{seen.Addr()} }
			if mut != nil {
				mut(c)
			}
		}
	}
	rq := newCarrierQueue()
	r := newTestNodeFull(t, cards.Visible, false, []carrier.Listener{rq}, nil, relayRoleCards, func(c *node.Config) {
		c.Profile = node.Profile{Platform: node.PlatformServer, Roles: []node.Role{node.RoleRelay}}
		c.Features = node.AppFeatures()
	})
	a := newTestNodeFull(t, visA, false, nil, nil, publicListener(w.aSeen.Addr().String(), 50000), side(0, w.aSeen, &w.pa, mutA))
	b := newTestNodeFull(t, cards.Visible, false, nil, nil, publicListener(w.bSeen.Addr().String(), 61000), side(1, w.bSeen, &w.pb, mutB))
	mod := &fakeModule{got: make(chan node.Peer, 4), errs: make(chan error, 4)}
	registerFakeModule(t, a.rt, mod)
	registerFakeModule(t, b.rt, mod)
	r.start(t)
	a.start(t)
	b.start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	t.Cleanup(cancel)
	for i, n := range []*testNode{a, b} {
		pair := memcarrier.NewQUIC()
		rq.push(carrierFrom{Carrier: pair.Server, from: []netip.AddrPort{w.aSeen, w.bSeen}[i]})
		if _, _, err := n.rt.Session(ctx, r.id.DeviceID, node.DialOpt{Card: r.peerCard(t),
			Carrier: carrierFrom{Carrier: pair.Client, from: rSeen}}); err != nil {
			t.Fatalf("dial R: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	w.relayWorld = &relayWorld{r: r, a: a, b: b, mod: mod, ctx: ctx, cancel: cancel}
	return w
}

func (w *socketWorld) bothDirect() bool {
	return w.a.rt.DirectUp(w.b.id.DeviceID) && w.b.rt.DirectUp(w.a.id.DeviceID)
}

func eventuallyIn(t *testing.T, d time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("no %s within %v", what, d)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Two nodes without a listener get a direct path through their punch sockets, and get it again after
// it died: the engine of the session keeps at it (the wiring of Maintain, not of one Run).
func TestPunchSocketsGiveADirectPathAndGiveItBack(t *testing.T) {
	t.Parallel()
	w := newSocketWorld(t, nil, nil)
	w.openChat(t)
	eventuallyIn(t, 20*time.Second, "direct path through the punch sockets", w.bothDirect)

	// The paths end, the network stays whole: only a new round of the engine brings a direct path
	// back (a path that merely stopped answering would come back by itself and prove nothing).
	w.a.rt.AbandonDirect(w.b.id.DeviceID)
	eventuallyIn(t, 10*time.Second, "end of the direct paths", func() bool {
		return w.a.rt.DirectPaths(w.b.id.DeviceID) == 0 && w.b.rt.DirectPaths(w.a.id.DeviceID) == 0
	})
	eventuallyIn(t, 60*time.Second, "direct path again", w.bothDirect)
}

// Switching direct connections off closes the sockets: no port is left open, and the session stays on
// the relay.
func TestPunchSocketClosesWhenDirectPathsAreSwitchedOff(t *testing.T) {
	t.Parallel()
	w := newSocketWorld(t, nil, nil)
	w.openChat(t)
	eventuallyIn(t, 20*time.Second, "direct path", w.bothDirect)
	if len(w.udp.open()) != 2 {
		t.Fatalf("sockets %v, want one a side", w.udp.open())
	}
	w.a.rt.SetCallRoute(route.Relay)
	eventuallyIn(t, 10*time.Second, "closing of A's socket", func() bool { return len(w.udp.open()) == 1 })
	eventuallyIn(t, 40*time.Second, "loss of the direct path", func() bool { return !w.a.rt.DirectUp(w.b.id.DeviceID) })
	_ = w.openChat(t)
}

// Behind a proxy, with sockets opened by somebody else, no socket is ever made and no datagram sent.
func TestNoPunchSocketBehindADialerOfTheApplication(t *testing.T) {
	t.Parallel()
	var d net.Dialer
	own := func(c *node.Config) {
		c.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if network == "udp" {
				return nil, errors.New("no udp")
			}
			return d.DialContext(ctx, network, addr)
		}
	}
	w := newSocketWorld(t, own, nil)
	w.openChat(t)
	time.Sleep(3 * time.Second)
	if n := w.opened[0].Load(); n != 0 {
		t.Fatalf("A opened %d punch sockets beside its dialer", n)
	}
	if w.a.rt.DirectUp(w.b.id.DeviceID) {
		t.Fatal("A got a direct path")
	}
	if w.pa.Ready() {
		t.Fatal("the punch socket of A says it can punch")
	}
}

// The socket's key is its own: neither the device's masking key nor one a card names.
func TestPunchSocketKeyIsFreshAndInNoCard(t *testing.T) {
	t.Parallel()
	w := newSocketWorld(t, nil, nil)
	w.openChat(t)
	eventuallyIn(t, 20*time.Second, "direct path", w.bothDirect)
	mask := w.pa.Net(w.b.id.DeviceID, 0).(interface{ Mask() []byte }).Mask()
	if len(mask) != 33 {
		t.Fatalf("mask %x", mask)
	}
	for _, n := range []*testNode{w.a, w.b} {
		for _, k := range n.peerCard(t).MaskKeys() {
			if string(k.GetKey()) == string(mask) {
				t.Fatal("the key of the punch socket is in a card")
			}
		}
	}
}

// Anonymous mode never punches: no socket is made.
func TestNoPunchSocketInAnonymousMode(t *testing.T) {
	t.Parallel()
	w := newSocketWorldAs(t, cards.Anonymous, nil, nil)
	w.openChat(t)
	time.Sleep(3 * time.Second)
	if n := w.opened[0].Load(); n != 0 || w.pa.Ready() || w.a.rt.DirectUp(w.b.id.DeviceID) {
		t.Fatalf("anonymous A: %d sockets, ready %v", n, w.pa.Ready())
	}
}

// A peer that may no longer learn this node's address loses the paths of the socket at once.
func TestPunchSocketDropsThePathOfARemovedContact(t *testing.T) {
	t.Parallel()
	w := newSocketWorld(t, nil, nil)
	w.openChat(t)
	eventuallyIn(t, 20*time.Second, "direct path", w.bothDirect)
	before := w.udp.open()
	w.mayLearn.Store(false)
	eventuallyIn(t, 10*time.Second, "end of the direct paths", func() bool {
		return w.a.rt.DirectPaths(w.b.id.DeviceID) == 0 && w.b.rt.DirectPaths(w.a.id.DeviceID) == 0
	})
	// the sockets that carried them are gone with their ports
	eventuallyIn(t, 10*time.Second, "closing of the old sockets", func() bool {
		for _, a := range w.udp.open() {
			if slices.Contains(before, a) {
				return false
			}
		}
		return true
	})
	_ = w.openChat(t)
}

// The router is asked to forward the socket's port, the forwarded address goes into the offer when
// its external IP is the one the relay sees, and the forwarding ends with the socket. Private
// addresses are offered only behind one NAT.
func TestPunchSocketPortIsForwardedAndOffered(t *testing.T) {
	t.Parallel()
	g := &pcpRouter{} // external 8.8.4.4:41000, the IP the relay sees A at
	lan := netip.MustParseAddr("192.168.7.7")
	w := newSocketWorld(t, func(c *node.Config) {
		c.PortMap = g.config()
		ps := c.PunchNet.(*node.PunchSocket)
		ps.MapPort = true
		ps.LocalAddrs = func() []netip.Addr { return []netip.Addr{lan} }
	}, nil)
	w.openChat(t)
	eventuallyIn(t, 20*time.Second, "direct path", w.bothDirect)
	var port uint16
	for _, a := range w.udp.open() {
		if a.Addr() == w.aSeen.Addr() {
			port = a.Port()
		}
	}
	eventuallyIn(t, 10*time.Second, "the request to forward the port", func() bool { return g.mapped(port, false) })
	offered := func() []netip.AddrPort {
		return w.pa.Net(w.b.id.DeviceID, 0).OwnAddrs()
	}
	want := netip.AddrPortFrom(w.aSeen.Addr(), routerExtPort)
	eventuallyIn(t, 10*time.Second, "the forwarded address in the offer", func() bool { return slices.Contains(offered(), want) })
	got := offered()
	if !slices.Contains(got, netip.AddrPortFrom(w.aSeen.Addr(), port)) {
		t.Fatalf("the observed address with the socket's port is not offered: %v", got)
	}
	for _, a := range got {
		if a.Addr().IsPrivate() {
			t.Fatalf("a private address is offered to a peer behind another NAT: %v", got)
		}
	}
	w.a.rt.SetCallRoute(route.Relay)
	eventuallyIn(t, 10*time.Second, "the end of the forwarding", func() bool { return g.mapped(port, true) })
}

// The socket looks at an Init only from the IP of a target of the attempt that runs: a stranger who
// knows the port and even the key gets no flow, and no carrier reaches the accept path. (The filter is
// the main protection of the socket; noise3 has its own test of the mechanism, this one of its use.)
func TestPunchSocketIgnoresInitsFromStrangers(t *testing.T) {
	t.Parallel()
	w := newSocketWorld(t, nil, nil)
	w.openChat(t)
	eventuallyIn(t, 20*time.Second, "direct path", w.bothDirect)
	mask := w.pa.Net(w.b.id.DeviceID, 0).(interface{ Mask() []byte }).Mask()
	var target netip.AddrPort
	for _, a := range w.udp.open() {
		if a.Addr() == w.aSeen.Addr() {
			target = a
		}
	}
	if !target.IsValid() || len(mask) != 33 {
		t.Fatalf("the stand is wrong: socket %v, key %x", target, mask)
	}
	var key noise3.MaskKey
	if _, err := rand.Read(key.Private[:]); err != nil {
		t.Fatal(err)
	}
	stranger, err := noise3.NewListener(noise3.ListenerConfig{
		Conn: w.udp.listen(netip.MustParseAddrPort("7.7.7.7:5555")), Keys: []noise3.MaskKey{key}})
	if err != nil {
		t.Fatal(err)
	}
	defer stranger.Close()
	var pub [32]byte
	copy(pub[:], mask[1:])
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	c, err := stranger.DialFrom(ctx, noise3.DialerConfig{MaskKey: &pub}, carrier.DialRequest{
		Addr: &pb.Addr{Suite: objects.SuiteNoise3, Host: target.Addr().String(), Port: uint32(target.Port())}}, 24)
	if err == nil {
		_ = c.Close()
		t.Fatal("a stranger completed a handshake with the punch socket")
	}
}
