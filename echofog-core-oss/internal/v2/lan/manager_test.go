package lan

import (
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"reflect"
	"regexp"
	"testing"
	"time"
)

type memConn struct {
	tr      *memTransport
	ifc     IfaceInfo
	handler func(Datagram)
	sent    []Out
	closed  bool
	rotated int
	rotErr  error
}

func (c *memConn) Send(o Out) error            { c.tr.sends++; c.sent = append(c.sent, o); return nil }
func (c *memConn) SetHandler(h func(Datagram)) { c.handler = h }
func (c *memConn) Rotate() error               { c.rotated++; return c.rotErr }
func (c *memConn) BeaconAddr() netip.AddrPort  { return netip.AddrPortFrom(c.ifc.Addr, 40000) }
func (c *memConn) Close() error                { c.closed = true; c.tr.closes++; return nil }

type memTransport struct {
	ifaces               []IfaceInfo
	failOn               map[int]error
	opens, sends, closes int
	conns                []*memConn
}

func (m *memTransport) Interfaces() ([]IfaceInfo, error) { return m.ifaces, nil }
func (m *memTransport) Open(ifc IfaceInfo) (Conn, error) {
	if err := m.failOn[ifc.Index]; err != nil {
		return nil, err
	}
	m.opens++
	c := &memConn{tr: m, ifc: ifc}
	m.conns = append(m.conns, c)
	return c, nil
}

func goodIface(i int) IfaceInfo {
	a := netip.AddrFrom4([4]byte{192, 168, byte(i), 10})
	return IfaceInfo{Iface: Iface{Index: i, Addr: a, Prefixes: []netip.Prefix{netip.PrefixFrom(a, 24).Masked()}}, Name: "eth", Up: true, Network: NetworkPrivate}
}

// ownNets are the networks the user of the test rig has marked as their own.
var ownNets = map[string]bool{"home": true, "open": true}

func newMgr(t *testing.T, st *Settings, tr *memTransport) (*Manager, *tnode, *[]Event) {
	t.Helper()
	clk := &testClock{t: epoch0}
	a := newNode(t, "a", 1, "192.168.1.10", clk)
	b := newNode(t, "b", 2, "192.168.1.20", clk)
	know(a, b)
	var events []Event
	m := NewManager(ManagerConfig{
		Engine: a.e, Transport: tr, Settings: func() Settings { return *st },
		Sink:  func(e Event) { events = append(events, e) },
		After: func(d time.Duration, f func()) { f() },
		Own:   func(id string) bool { return ownNets[id] },
	})
	t.Cleanup(m.Close)
	return m, a, &events
}

// R13: hard-off modes open no socket and send nothing; flipping a mode closes sockets and wipes keys in the same tick.
func TestHardOffModes(t *testing.T) {
	for name, st := range map[string]Settings{
		"anonymous": {Mode: ModeOn, Anonymous: true},
		"strict":    {Mode: ModeOn, Strict: true},
		"proxy":     {Mode: ModeAuto, Proxy: true},
		"off":       {Mode: ModeOff},
		"tunnel":    {Mode: ModeAuto, FullTunnel: true},
	} {
		st := st
		tr := &memTransport{ifaces: []IfaceInfo{goodIface(1)}}
		m, _, _ := newMgr(t, &st, tr)
		m.Tick()
		if tr.opens != 0 || tr.sends != 0 {
			t.Fatalf("%s: opens=%d sends=%d", name, tr.opens, tr.sends)
		}
	}
	st := Settings{Mode: ModeOn}
	tr := &memTransport{ifaces: []IfaceInfo{goodIface(1)}}
	m, a, _ := newMgr(t, &st, tr)
	m.Tick()
	if tr.opens != 1 || tr.sends == 0 {
		t.Fatalf("enabled: opens=%d sends=%d", tr.opens, tr.sends)
	}
	st.Anonymous = true
	m.Tick()
	if tr.closes != 1 || a.e.cachedKeys() != 0 {
		t.Fatalf("hard off did not close (%d) and wipe (%d keys)", tr.closes, a.e.cachedKeys())
	}
	if s := m.State(); s.State != "locked" {
		t.Fatalf("state %+v", s)
	}
	sends := tr.sends
	m.Tick()
	if tr.sends != sends {
		t.Fatal("sent while locked")
	}
}

// In auto mode nothing is sent or read except on networks the user marked as their own, whatever the OS calls
// them; a network the OS calls public gets nothing even if marked, and one without an identifier cannot be marked.
func TestAutoOnlyOnMarkedNetworks(t *testing.T) {
	st := Settings{Mode: ModeAuto}
	home, cafe, nameless, open := goodIface(1), goodIface(2), goodIface(3), goodIface(4)
	home.NetID, home.Network = "home", NetworkUnknown
	cafe.NetID = "cafe" // the OS calls it private
	open.NetID, open.Network = "open", NetworkPublic
	tr := &memTransport{ifaces: []IfaceInfo{cafe, nameless, open}}
	m, _, _ := newMgr(t, &st, tr)
	m.Tick()
	if tr.opens != 0 || tr.sends != 0 {
		t.Fatalf("no marked network here: opens=%d sends=%d", tr.opens, tr.sends)
	}
	if s := m.State(); s.State != "off" || s.Reason != "unmarked" {
		t.Fatalf("state %+v", s)
	}
	if got := m.Networks(); !slices.Equal(got, []string{"cafe", "open"}) {
		t.Fatalf("networks %v", got)
	}
	tr.ifaces = []IfaceInfo{home, cafe}
	m.Tick()
	if tr.opens != 1 || tr.conns[0].ifc.Index != 1 || tr.sends == 0 {
		t.Fatalf("marked network: opens=%d sends=%d", tr.opens, tr.sends)
	}
	delete(ownNets, "home")
	defer func() { ownNets["home"] = true }()
	sends := tr.sends
	m.Tick()
	if tr.closes != 1 || tr.sends != sends {
		t.Fatalf("unmarked: closes=%d, sent %d more", tr.closes, tr.sends-sends)
	}
}

func TestInterfaceFilters(t *testing.T) {
	st := Settings{}
	st.Mode = ModeOn
	bad := []IfaceInfo{goodIface(4), goodIface(5), goodIface(6), goodIface(7), goodIface(8)}
	bad[0].Loopback, bad[1].PointToPoint, bad[2].Tunnel, bad[3].Virtual, bad[4].Up = true, true, true, true, false
	tr2 := &memTransport{ifaces: bad}
	m2, _, _ := newMgr(t, &st, tr2)
	m2.Tick()
	if tr2.opens != 0 {
		t.Fatalf("filtered interfaces opened: %d", tr2.opens)
	}
	many := []IfaceInfo{}
	for i := 1; i <= 6; i++ {
		many = append(many, goodIface(i))
	}
	tr3 := &memTransport{ifaces: many}
	m3, _, _ := newMgr(t, &st, tr3)
	m3.Tick()
	if tr3.opens != MaxInterfaces {
		t.Fatalf("%d interfaces opened, cap %d", tr3.opens, MaxInterfaces)
	}
}

func TestNoContactsNoSocket(t *testing.T) {
	st := Settings{Mode: ModeOn}
	tr := &memTransport{ifaces: []IfaceInfo{goodIface(1)}}
	m, a, _ := newMgr(t, &st, tr)
	a.dir.set()
	m.Tick()
	if tr.opens != 0 || tr.sends != 0 {
		t.Fatal("socket opened without a contact")
	}
}

// R29: a refused socket leaves the feature off for that interface and the rest alive.
func TestPortBusyDegradesSilently(t *testing.T) {
	st := Settings{Mode: ModeOn}
	tr := &memTransport{ifaces: []IfaceInfo{goodIface(1), goodIface(2)}, failOn: map[int]error{1: errors.New("address in use")}}
	m, _, _ := newMgr(t, &st, tr)
	m.Tick()
	if tr.opens != 1 || tr.conns[0].ifc.Index != 2 {
		t.Fatal("the other interface must still open")
	}
	tr1 := &memTransport{ifaces: []IfaceInfo{goodIface(1)}, failOn: map[int]error{1: errors.New("address in use")}}
	m1, _, _ := newMgr(t, &st, tr1)
	m1.Tick()
	if s := m1.State(); s.State != "unavailable" {
		t.Fatalf("state %+v", s)
	}
}

func TestRotateOnNewEpochAndReceivePath(t *testing.T) {
	st := Settings{Mode: ModeOn}
	tr := &memTransport{ifaces: []IfaceInfo{goodIface(1)}}
	m, a, _ := newMgr(t, &st, tr)
	m.Tick()
	a.clk.Add(EpochSeconds * time.Second)
	m.Tick()
	if len(tr.conns) == 0 {
		t.Fatal("no socket opened")
	}
	if tr.conns[0].rotated == 0 {
		t.Fatal("beacon socket not rotated for the new epoch")
	}
	tr.conns[0].handler(Datagram{From: netip.MustParseAddrPort("192.168.1.99:4000"), Data: []byte("junk")})
}

// R27
func TestProfileFieldDefaults(t *testing.T) {
	for _, c := range []struct {
		s       string
		present bool
		want    Mode
	}{{"", false, ModeAuto}, {"auto", true, ModeAuto}, {"on", true, ModeOn}, {"off", true, ModeOff}, {"maybe", true, ModeOff}, {"", true, ModeOff}} {
		if got := ParseMode(c.s, c.present); got != c.want {
			t.Fatalf("%q/%v -> %q, want %q", c.s, c.present, got, c.want)
		}
	}
}

// R28
func TestEventsCarryNoIdentifiers(t *testing.T) {
	var id DeviceID
	id[0] = 7
	evs := []Event{
		{Kind: EventNearbyOn, Device: id, Addr: netip.MustParseAddr("192.168.1.10"), Ports: []PortSuite{{3, 9001}}},
		{Kind: EventNearbyOff, Device: id},
	}
	ip := regexp.MustCompile(`\d+\.\d+\.\d+\.\d+|:\d{4,5}|fe80`)
	for _, e := range evs {
		p, ok := ToPublic(e)
		if !ok || p.Name != "lan.nearby" {
			t.Fatalf("event %+v -> %+v", e, p)
		}
		raw, _ := json.Marshal(p)
		if ip.Match(raw) {
			t.Fatalf("identifier in %s", raw)
		}
	}
	if _, ok := ToPublic(Event{Kind: EventDial, Device: id, Addr: netip.MustParseAddr("192.168.1.10")}); ok {
		t.Fatal("the dial request must not leave the process")
	}
	rt := reflect.TypeOf(PublicEvent{})
	for i := 0; i < rt.NumField(); i++ {
		if k := rt.Field(i).Type.Kind(); k != reflect.String && k != reflect.Bool {
			t.Fatalf("field %s is %v", rt.Field(i).Name, k)
		}
	}
}
