package lan

import (
	"errors"
	"net/netip"
	"testing"
	"time"
)

// A flip to a hard-off mode takes effect on the next datagram, not at the next tick (§8).
func TestHardOffAppliesWithoutWaitingForTick(t *testing.T) {
	st := Settings{Mode: ModeOn}
	tr := &memTransport{ifaces: []IfaceInfo{goodIface(1)}}
	m, a, _ := newMgr(t, &st, tr)
	m.Tick()
	if len(tr.conns) != 1 {
		t.Fatal("not open")
	}
	b := newNode(t, "b", 2, "192.168.1.20", a.clk)
	know(a, b)
	good := bd(t, b)
	st.Anonymous = true
	before := tr.sends
	tr.conns[0].handler(Datagram{From: b.bsrc, Data: good})
	if tr.sends != before || a.e.Stats().Matched != 0 {
		t.Fatal("a datagram was processed after the hard-off flip")
	}
	m.Poke()
	if tr.closes != 1 {
		t.Fatal("Poke did not close the sockets")
	}
}

func TestInterfaceAddressChangeReopens(t *testing.T) {
	st := Settings{Mode: ModeOn}
	tr := &memTransport{ifaces: []IfaceInfo{goodIface(1)}}
	m, _, _ := newMgr(t, &st, tr)
	m.Tick()
	moved := goodIface(1)
	moved.Addr = netip.MustParseAddr("192.168.1.55")
	tr.ifaces = []IfaceInfo{moved}
	m.Tick()
	if tr.opens != 2 || tr.closes != 1 {
		t.Fatalf("opens=%d closes=%d after an address change", tr.opens, tr.closes)
	}
}

func TestFailedRotateReopens(t *testing.T) {
	st := Settings{Mode: ModeOn}
	tr := &memTransport{ifaces: []IfaceInfo{goodIface(1)}}
	m, a, _ := newMgr(t, &st, tr)
	m.Tick()
	tr.conns[0].rotErr = errors.New("rotate failed")
	a.clk.Add(EpochSeconds * time.Second)
	m.Tick()
	if tr.closes != 1 {
		t.Fatal("a socket that cannot rotate must be closed")
	}
	m.Tick()
	if tr.opens != 2 {
		t.Fatal("not reopened on the next tick")
	}
}

// Callbacks run outside the manager lock: OnState may call State and Close may not deadlock.
func TestStateCallbackMayCallState(t *testing.T) {
	st := Settings{Mode: ModeOn}
	tr := &memTransport{ifaces: []IfaceInfo{goodIface(1)}}
	clk := &testClock{t: epoch0}
	a := newNode(t, "a", 1, "192.168.1.10", clk)
	b := newNode(t, "b", 2, "192.168.1.20", clk)
	know(a, b)
	var m *Manager
	got := make(chan State, 8)
	m = NewManager(ManagerConfig{Engine: a.e, Transport: tr, Settings: func() Settings { return st },
		After:   func(d time.Duration, f func()) { f() },
		OnState: func(s State) { got <- m.State() }})
	done := make(chan struct{})
	go func() { m.Tick(); m.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("deadlock")
	}
}

// One beacon carries slots for several devices: each device gets its own ack for that nonce.
func TestAckPerDeviceNotPerNonce(t *testing.T) {
	clk := &testClock{t: epoch0}
	a := newNode(t, "a", 1, "192.168.1.10", clk)
	m1 := newNode(t, "m1", 5, "192.168.1.51", clk)
	m2 := newNode(t, "m2", 6, "192.168.1.52", clk)
	know(a, m1)
	know(a, m2)
	var n [16]byte
	copy(n[:], bd(t, a)[:16])
	acks := 0
	for _, m := range []*tnode{m1, m2} {
		var ch [16]byte
		ch[0] = m.id[0]
		acks += len(a.e.Receive(a.ifc, m.bsrc, true, craftProbe(t, m, a, n, ch, [16]byte{})).Out)
	}
	if acks != 2 {
		t.Fatalf("%d acks for two devices sharing one beacon nonce, want 2", acks)
	}
}

// A probe naming a beacon sent on another interface gets no ack.
func TestProbeForOtherInterfaceNoAck(t *testing.T) {
	clk := &testClock{t: epoch0}
	a := newNode(t, "a", 1, "192.168.1.10", clk)
	m := newNode(t, "m", 5, "192.168.1.50", clk)
	know(a, m)
	var n [16]byte
	copy(n[:], bd(t, a)[:16])
	other := a.ifc
	other.Index = 2
	pkt := craftProbe(t, m, a, n, [16]byte{1}, [16]byte{})
	if len(a.e.Receive(other, m.bsrc, true, pkt).Out) != 0 {
		t.Fatal("ack on an interface the beacon was not sent on")
	}
}
