package lan

import (
	"crypto/ecdh"
	"crypto/rand"
	"net/netip"
	"sync"
	"testing"
	"time"
)

type testKeys struct{ privs []*ecdh.PrivateKey } // newest first

func newTestKeys(t testing.TB, n int) *testKeys {
	t.Helper()
	k := &testKeys{}
	for i := 0; i < n; i++ {
		p, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		k.privs = append(k.privs, p)
	}
	return k
}

func (k *testKeys) Publics() [][]byte {
	var out [][]byte
	for _, p := range k.privs {
		out = append(out, p.PublicKey().Bytes())
	}
	return out
}

func (k *testKeys) DH(own, peer []byte) ([]byte, error) {
	for _, p := range k.privs {
		if string(p.PublicKey().Bytes()) == string(own) {
			pk, err := ecdh.X25519().NewPublicKey(peer)
			if err != nil {
				return nil, err
			}
			return p.ECDH(pk)
		}
	}
	return nil, errStubKey
}

var errStubKey = errorString("no such own key")

type errorString string

func (e errorString) Error() string { return string(e) }

type testDir struct {
	mu   sync.Mutex
	devs []Device
}

func (d *testDir) Devices() []Device {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]Device(nil), d.devs...)
}
func (d *testDir) set(devs ...Device) { d.mu.Lock(); d.devs = devs; d.mu.Unlock() }

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *testClock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// tnode is one simulated host.
type tnode struct {
	name   string
	id     DeviceID
	keys   *testKeys
	dir    *testDir
	clk    *testClock
	e      *Engine
	ifc    Iface
	bsrc   netip.AddrPort // beacon socket address
	events []Event
}

var epoch0 = time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)

func newNode(t testing.TB, name string, id byte, ip string, clk *testClock, ports ...PortSuite) *tnode {
	t.Helper()
	n := &tnode{name: name, keys: newTestKeys(t, 1), dir: &testDir{}, clk: clk}
	n.id[0] = id
	addr := netip.MustParseAddr(ip)
	pfx := netip.PrefixFrom(addr, 24)
	if addr.Is6() {
		pfx = netip.PrefixFrom(addr, 64)
	}
	n.ifc = Iface{Index: 1, Addr: addr, Prefixes: []netip.Prefix{pfx.Masked()}}
	n.bsrc = netip.AddrPortFrom(addr, 40000+uint16(id))
	if len(ports) == 0 {
		ports = []PortSuite{{Suite: 3, Port: 9000 + uint16(id)}}
	}
	e, err := NewEngine(Config{
		Self: n.id, Directory: n.dir, Keys: n.keys,
		Env:   Env{Now: clk.Now, Rand: rand.Reader},
		Ports: func() []PortSuite { return ports },
	})
	if err != nil {
		t.Fatal(err)
	}
	n.e = e
	t.Cleanup(e.Close)
	return n
}

// know makes a and b mutual contacts.
func know(a, b *tnode) {
	a.dir.set(append(a.dir.Devices(), Device{ID: b.id, HS: b.keys.Publics(), Active: a.clk.Now()})...)
	b.dir.set(append(b.dir.Devices(), Device{ID: a.id, HS: a.keys.Publics(), Active: b.clk.Now()})...)
}

type tlink struct {
	nodes []*tnode
	sent  int // datagrams put on the wire
}

func newLink(nodes ...*tnode) *tlink { return &tlink{nodes: nodes} }

func (l *tlink) byAddr(ap netip.AddrPort) *tnode {
	for _, n := range l.nodes {
		if n.bsrc == ap {
			return n
		}
	}
	return nil
}

type delivery struct {
	to      *tnode
	from    netip.AddrPort
	unicast bool
	data    []byte
}

// run delivers outs of from (and everything they cause) instantly, ignoring Delay.
func (l *tlink) run(from *tnode, outs []Out) {
	var q []delivery
	push := func(src *tnode, outs []Out) {
		for _, o := range outs {
			l.sent++
			if o.Multicast {
				for _, n := range l.nodes {
					if n != src {
						q = append(q, delivery{n, src.bsrc, false, o.Data})
					}
				}
			} else if n := l.byAddr(o.To); n != nil {
				q = append(q, delivery{n, src.bsrc, true, o.Data})
			}
		}
	}
	push(from, outs)
	for guard := 0; len(q) > 0 && guard < 10000; guard++ {
		d := q[0]
		q = q[1:]
		res := d.to.e.Receive(d.to.ifc, d.from, d.unicast, d.data)
		d.to.events = append(d.to.events, res.Events...)
		push(d.to, res.Out)
	}
}

func (n *tnode) count(kind EventKind) int {
	c := 0
	for _, e := range n.events {
		if e.Kind == kind {
			c++
		}
	}
	return c
}

// pair builds two mutual nodes on one link.
func pair(t testing.TB) (*tnode, *tnode, *tlink, *testClock) {
	t.Helper()
	clk := &testClock{t: epoch0}
	a := newNode(t, "a", 1, "192.168.1.10", clk)
	b := newNode(t, "b", 2, "192.168.1.20", clk)
	know(a, b)
	return a, b, newLink(a, b), clk
}

func bdi(t testing.TB, n *tnode, ifc Iface) []byte {
	t.Helper()
	outs := n.e.Beacons(ifc)
	if len(outs) == 0 {
		t.Fatal("no beacon")
	}
	return outs[0].Data
}

func bd(t testing.TB, n *tnode) []byte { t.Helper(); return bdi(t, n, n.ifc) }
