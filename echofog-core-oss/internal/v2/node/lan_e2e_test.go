package node_test

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/lan"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	rp "github.com/echofog/echofog-core/internal/v2/routepolicy"
	"github.com/echofog/echofog-core/internal/v2/service"
)

// segment is an in-memory LAN: every multicast datagram of one conn reaches the others, a unicast one
// reaches the conn bound to the address. It has no route out.
type segment struct {
	mu    sync.Mutex
	conns map[netip.AddrPort]*segConn
}

type segConn struct {
	seg  *segment
	addr netip.AddrPort
	mu   sync.Mutex
	h    func(lan.Datagram)
}

type segTransport struct {
	seg  *segment
	ifc  lan.IfaceInfo
	slot uint16
}

func (s *segTransport) Interfaces() ([]lan.IfaceInfo, error) { return []lan.IfaceInfo{s.ifc}, nil }
func (s *segTransport) Open(lan.IfaceInfo) (lan.Conn, error) {
	c := &segConn{seg: s.seg, addr: netip.AddrPortFrom(s.ifc.Addr, 40000+s.slot)}
	s.seg.mu.Lock()
	s.seg.conns[c.addr] = c
	s.seg.mu.Unlock()
	return c, nil
}

func (c *segConn) SetHandler(h func(lan.Datagram)) { c.mu.Lock(); c.h = h; c.mu.Unlock() }
func (c *segConn) Rotate() error                   { return nil }
func (c *segConn) Close() error {
	c.seg.mu.Lock()
	delete(c.seg.conns, c.addr)
	c.seg.mu.Unlock()
	return nil
}
func (c *segConn) Send(o lan.Out) error {
	c.seg.mu.Lock()
	var to []*segConn
	for a, other := range c.seg.conns {
		if o.Multicast && other != c || !o.Multicast && a == o.To {
			to = append(to, other)
		}
	}
	c.seg.mu.Unlock()
	for _, t := range to {
		t.mu.Lock()
		h := t.h
		t.mu.Unlock()
		if h != nil {
			d := lan.Datagram{From: c.addr, Unicast: !o.Multicast, Data: append([]byte(nil), o.Data...), LocalPort: t.addr.Port()}
			go h(d)
		}
	}
	return nil
}

// lanDialer is the noise3 dialer of the test LAN: it hands the dialed node's listener the server end of a
// memory carrier, and records what was dialed.
type lanDialer struct {
	target *carrierQueue
	mu     sync.Mutex
	dials  []dialCall
	// from, when set, gives the accepting end of a dialed carrier the address it would see on the segment. The dialing
	// end names none, as the noise3 carrier of a dialer.
	from  netip.Addr
	down  bool // the segment carries no more: dials fail
	pairs []*memcarrier.Pair
	seen  func(carrier.DialRequest) // told of every dial
}

// cut takes the segment away: the carriers dialed over it die and no new one opens.
func (d *lanDialer) cut() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.down = true
	for _, p := range d.pairs {
		p.Drop()
	}
}

func (d *lanDialer) Dial(_ context.Context, req carrier.DialRequest) (mux.Carrier, error) {
	if d.seen != nil {
		d.seen(req)
	}
	d.mu.Lock()
	d.dials = append(d.dials, dialCall{objects.SuiteNoise3, req.Addr.GetHost()})
	if d.down {
		d.mu.Unlock()
		return nil, errors.New("the segment is gone")
	}
	p := memcarrier.NewQUIC()
	d.pairs = append(d.pairs, p)
	d.mu.Unlock()
	if !d.from.IsValid() {
		d.target.push(p.Server)
		return p.Client, nil
	}
	d.target.push(carrierFrom{p.Server, netip.AddrPortFrom(d.from, 40100)})
	return p.Client, nil
}

func (d *lanDialer) hosts() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var h []string
	for _, c := range d.dials {
		h = append(h, c.host)
	}
	return h
}

// R1/R2: two nodes with no route out and no DHT, bootstrap or relay find each other on the segment, the
// ordinary handshake runs over the local address the ack named, and a chat stream opens both ways.
func TestLANTwoNodesFindEachOtherAndTalkWithoutAnyRoute(t *testing.T) {
	t.Parallel()
	p := newLANPair(t)
	a, b, da, db, la, lb := p.a, p.b, p.da, p.db, p.la, p.lb
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	defer func() {
		if t.Failed() {
			t.Logf("a: %+v %+v / b: %+v %+v / dials a=%v b=%v", la.State(), la.Stats(), lb.State(), lb.Stats(), da.hosts(), db.hosts())
		}
	}()

	waitFor(t, 45*time.Second, "a session over the local address", func() bool {
		return node.OpenSessions(a.rt) > 0 && node.OpenSessions(b.rt) > 0
	})
	for _, c := range []struct{ from, to *testNode }{{a, b}, {b, a}} {
		_, st, err := c.from.rt.Open(ctx, c.to.id.DeviceID, service.Chat, node.DialOpt{})
		if err != nil {
			t.Fatalf("chat stream: %v", err)
		}
		_ = st.Close()
	}
	// R2: the only dials were noise3 to a local address of the segment; nothing else was asked for.
	for _, d := range []*lanDialer{da, db} {
		for _, h := range d.hosts() {
			if !strings.HasPrefix(h, "192.168.7.") {
				t.Fatalf("dialed %q, not an address of the segment", h)
			}
		}
	}
	if len(da.hosts())+len(db.hosts()) == 0 {
		t.Fatal("no dial over the segment: the session came from somewhere else")
	}
}

// lanPair is two contacts on one segment with the feature running; unlisted takes each out of the other's contacts.
type lanPair struct {
	a, b     *testNode
	da, db   *lanDialer
	la, lb   *node.LAN
	unlisted atomic.Bool
}

func newLANPair(t *testing.T) *lanPair {
	t.Helper()
	pair := &lanPair{}
	qa, qb := newCarrierQueue(), newCarrierQueue()
	da, db := &lanDialer{target: qb}, &lanDialer{target: qa}
	mk := func(q *carrierQueue, d *lanDialer, port uint32) *testNode {
		reg := carrier.NewRegistry()
		reg.RegisterDialer(objects.SuiteNoise3, d)
		return newTestNodeFull(t, cards.Visible, true, []carrier.Listener{q}, nil,
			func(c *cards.Config) { c.Listeners[0].Port = port },
			func(c *node.Config) {
				c.Registry, c.Chat = reg, true
				c.Country = func(netip.Addr) (string, bool) { return "", false } // no internet: no own country
				c.NetClass = rp.NetUnknown
			})
	}
	a, b := mk(qa, da, 4101), mk(qb, db, 4102)
	a.start(t)
	b.start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// The contacts met once before: a completed handshake binds each hs key to its device and leaves the card.
	p := memcarrier.NewQUIC()
	qb.push(p.Server)
	if _, _, err := a.rt.Session(ctx, b.id.DeviceID, node.DialOpt{Card: b.peerCard(t), Carrier: p.Client}); err != nil {
		t.Fatalf("first meeting: %v", err)
	}
	// The responder binds the initiator's hs key to its device when its own side of the handshake completes, which can
	// be a moment after the initiator's Session returns. Closing before that left b with no binding (so no contact for
	// the LAN: "no contacts") or with a session whose peer had already gone (an Open on it: "no live path").
	waitFor(t, 10*time.Second, "the responder has completed the first meeting", func() bool { return node.OpenSessions(b.rt) > 0 })
	for _, n := range []*testNode{a, b} {
		for _, est := range node.TableSessions(n.rt) {
			_ = est.Session.Close()
		}
	}
	waitFor(t, 10*time.Second, "sessions closed", func() bool { return node.OpenSessions(a.rt) == 0 && node.OpenSessions(b.rt) == 0 })

	for _, pr := range []struct {
		rt *testNode
		of *testNode
	}{{a, b}, {b, a}} {
		env, _ := pr.of.rt.Cards().Own(objects.ScopePeer)
		if err := pr.rt.rt.IngestPeerCard(env); err != nil {
			t.Fatalf("ingest card: %v", err)
		}
	}
	seg := &segment{conns: map[netip.AddrPort]*segConn{}}
	start := func(n, other *testNode, ip string, slot uint16) *node.LAN {
		addr := netip.MustParseAddr(ip)
		l, err := n.rt.StartLAN(node.LANOptions{
			Contacts: func() []node.LANContact {
				if pair.unlisted.Load() {
					return nil
				}
				return []node.LANContact{{Device: other.id.DeviceID, Active: time.Now()}}
			},
			Settings: func() lan.Settings { return lan.Settings{Mode: lan.ModeAuto} },
			// the way the app runs it: the user has marked this network as their own
			Own: func(id string) bool { return id == "home" },
			Transport: &segTransport{seg: seg, slot: slot, ifc: lan.IfaceInfo{
				Iface: lan.Iface{Index: 1, Addr: addr, Prefixes: []netip.Prefix{netip.PrefixFrom(addr, 24).Masked()}},
				Name:  "lan0", Up: true, NetID: "home"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(l.Stop)
		return l
	}
	pair.a, pair.b, pair.da, pair.db = a, b, da, db
	pair.la = start(a, b, "192.168.7.10", 1)
	pair.lb = start(b, a, "192.168.7.20", 2)
	return pair
}

func mustOwn(t *testing.T, n *testNode) []byte {
	t.Helper()
	env, ok := n.rt.Cards().Own(objects.ScopePeer)
	if !ok {
		t.Fatal("no peer card")
	}
	return env
}
