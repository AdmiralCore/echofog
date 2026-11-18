package lan

import (
	"crypto/rand"
	"math"
	"net/netip"
	"runtime"
	"testing"
	"time"
)

func total(outs []Out) int {
	n := 0
	for _, o := range outs {
		n += len(o.Data)
	}
	return n
}

// R1 (engine level): a beacon leads to probe, ack, nearby on both sides and a dial request.
func TestFindsEachOtherAndAsksForDial(t *testing.T) {
	a, b, l, _ := pair(t)
	l.run(a, a.e.Beacons(a.ifc))
	if b.count(EventNearbyOn) != 1 || a.count(EventNearbyOn) != 1 {
		t.Fatalf("nearby: a=%d b=%d", a.count(EventNearbyOn), b.count(EventNearbyOn))
	}
	var d *Event
	for i := range b.events {
		if b.events[i].Kind == EventDial {
			d = &b.events[i]
		}
	}
	if d == nil {
		t.Fatal("no dial request on the prober")
	}
	if d.Device != a.id || d.Addr != a.bsrc.Addr() || len(d.Ports) != 1 || d.Ports[0].Port != 9001 {
		t.Fatalf("dial: %+v", *d)
	}
	if a.count(EventDial) != 0 {
		t.Fatal("the acker has no ports of the peer and must not ask for a dial")
	}
}

func TestDialDelayLowerIDFirst(t *testing.T) {
	a, b, l, _ := pair(t) // a has the lower ID, b probes a
	l.run(a, a.e.Beacons(a.ifc))
	for _, e := range b.events {
		if e.Kind == EventDial && e.Delay != 5*time.Second {
			t.Fatalf("b is the higher ID and dials after 5 s, got %v", e.Delay)
		}
	}
	l.run(b, b.e.Beacons(b.ifc))
	var low time.Duration = -1
	for _, e := range a.events {
		if e.Kind == EventDial {
			low = e.Delay
		}
	}
	if low != 0 {
		t.Fatalf("lower ID dials at once, got %v", low)
	}
}

// R3: no stable bytes between beacons, over 1000 epochs.
func TestBeaconNoStableBytes(t *testing.T) {
	a, _, _, clk := pair(t)
	seen := map[[8]byte]struct{}{}
	var hist [256]float64
	nbytes := 0
	for ep := 0; ep < 1000; ep++ {
		clk.Add(EpochSeconds * time.Second)
		for i := 0; i < 8; i++ {
			outs := a.e.Beacons(a.ifc)
			if len(outs) != 1 || len(outs[0].Data) != PacketLen {
				t.Fatalf("beacon shape: %d outs", len(outs))
			}
			p := outs[0].Data
			for _, c := range p {
				hist[c]++
				nbytes++
			}
			for o := 0; o+8 <= len(p); o++ {
				var w [8]byte
				copy(w[:], p[o:o+8])
				if _, dup := seen[w]; dup {
					t.Fatalf("an 8-byte window repeats (epoch %d)", ep)
				}
				seen[w] = struct{}{}
			}
		}
	}
	exp := float64(nbytes) / 256
	chi := 0.0
	for _, h := range hist {
		chi += (h - exp) * (h - exp) / exp
	}
	if chi < 150 || chi > 400 { // 255 dof; p < 1e-9 bounds
		t.Fatalf("byte distribution not uniform: chi2=%.1f", chi)
	}
}

// R4: constant length and group count for 0, 1, 8, 9, 64 devices.
func TestBeaconLengthAndShapeConstant(t *testing.T) {
	clk := &testClock{t: epoch0}
	a := newNode(t, "a", 1, "192.168.1.10", clk)
	for _, tc := range []struct{ n, want int }{{0, 0}, {1, 1}, {8, 1}, {9, 2}, {64, 8}, {70, 8}} {
		var devs []Device
		for i := 0; i < tc.n; i++ {
			k := newTestKeys(t, 1)
			var id DeviceID
			id[0], id[1] = 9, byte(i)
			devs = append(devs, Device{ID: id, HS: k.Publics(), Active: clk.Now().Add(time.Duration(i) * time.Second)})
		}
		a.dir.set(devs...)
		outs := a.e.Beacons(a.ifc)
		if len(outs) != tc.want {
			t.Fatalf("%d devices: %d datagrams, want %d", tc.n, len(outs), tc.want)
		}
		last := time.Duration(0)
		for i, o := range outs {
			if len(o.Data) != PacketLen || !o.Multicast {
				t.Fatalf("datagram %d: len %d multicast %v", i, len(o.Data), o.Multicast)
			}
			if i > 0 && o.Delay-last < 100*time.Millisecond {
				t.Fatalf("groups %d ms apart", (o.Delay-last)/time.Millisecond)
			}
			if o.Delay > 1200*time.Millisecond {
				t.Fatalf("group delayed %v", o.Delay)
			}
			last = o.Delay
		}
	}
}

// R5: strangers never match.
func TestNonContactNeverMatches(t *testing.T) {
	a, b, _, clk := pair(t)
	c := newNode(t, "c", 3, "192.168.1.30", clk)
	c.dir.set(Device{ID: a.id, HS: a.keys.Publics(), Active: clk.Now()}) // c lists a, a does not list c
	d := newNode(t, "d", 4, "192.168.1.40", clk)
	// d knows b's public key but not its private key: its DH uses a random key.
	d.keys = &testKeys{privs: newTestKeys(t, 1).privs}
	d.e.cfg.Keys = &spoofKeys{pub: b.keys.Publics()[0], inner: d.keys}
	d.dir.set(Device{ID: a.id, HS: a.keys.Publics(), Active: clk.Now()})
	l := newLink(a, b, c, d)
	for i := 0; i < 300; i++ {
		l.run(a, a.e.Beacons(a.ifc))
		clk.Add(time.Second)
	}
	if len(c.events) != 0 || len(d.events) != 0 {
		t.Fatalf("strangers got events: c=%d d=%d", len(c.events), len(d.events))
	}
	if b.count(EventNearbyOn) == 0 {
		t.Fatal("the real contact must still match")
	}
}

type spoofKeys struct {
	pub   []byte
	inner *testKeys
}

func (s *spoofKeys) Publics() [][]byte { return [][]byte{s.pub} }
func (s *spoofKeys) DH(own, peer []byte) ([]byte, error) {
	return s.inner.DH(s.inner.Publics()[0], peer)
}

// R6: forged datagrams are dropped silently.
func TestForgedDatagramsDropped(t *testing.T) {
	a, b, _, _ := pair(t)
	good := bd(t, a)
	cases := map[string][]byte{}
	r := make([]byte, PacketLen)
	rand.Read(r)
	cases["random"] = r
	f := append([]byte(nil), good...)
	f[0] ^= 1
	cases["flipped nonce"] = f
	cases["short"] = good[:95]
	cases["long"] = append(append([]byte(nil), good...), 0)
	cases["empty"] = nil
	for name, p := range cases {
		res := b.e.Receive(b.ifc, a.bsrc, false, p)
		if len(res.Out) != 0 || len(res.Events) != 0 {
			t.Fatalf("%s: answered", name)
		}
	}
	// wrong source IP: the tag was made for a.bsrc's address
	res := b.e.Receive(b.ifc, netip.MustParseAddrPort("192.168.1.99:5555"), false, good)
	if len(res.Out) != 0 {
		t.Fatal("tag accepted from another source IP")
	}
	// reflected own beacon never creates a probe
	if res := a.e.Receive(a.ifc, a.bsrc, false, good); len(res.Out) != 0 {
		t.Fatal("own beacon reflected into a probe")
	}
	// a beacon sent by unicast is not a beacon
	if res := b.e.Receive(b.ifc, a.bsrc, true, good); len(res.Out) != 0 {
		t.Fatal("unicast beacon accepted")
	}
	// the genuine one still works
	if res := b.e.Receive(b.ifc, a.bsrc, false, good); len(res.Out) != 1 {
		t.Fatal("genuine beacon not answered")
	}
}

// R7: replay answered once; older than the window never.
func TestBeaconReplayOnce(t *testing.T) {
	a, b, _, clk := pair(t)
	good := bd(t, a)
	if len(b.e.Receive(b.ifc, a.bsrc, false, good).Out) != 1 {
		t.Fatal("first beacon not answered")
	}
	if len(b.e.Receive(b.ifc, a.bsrc, false, good).Out) != 0 {
		t.Fatal("replayed beacon answered")
	}
	clk.Add(31 * time.Second) // the probe limiter has run out: only the nonce cache stops the replay now
	if len(b.e.Receive(b.ifc, a.bsrc, false, good).Out) != 0 {
		t.Fatal("replay answered after the probe limiter expired")
	}
	old := bd(t, a)
	clk.Add(31 * time.Minute)
	if len(b.e.Receive(b.ifc, a.bsrc, false, old).Out) != 0 {
		t.Fatal("beacon older than the window answered")
	}
}

// R7b: a recording replayed from another host or off link yields no probe; random datagrams do not fill the replay cache.
func TestReplayOnOtherLinkNoProbe(t *testing.T) {
	a, b, _, _ := pair(t)
	good := bd(t, a)
	for _, src := range []string{"192.168.1.77:40001", "10.9.9.9:40001", "127.0.0.1:40001", "224.0.0.241:40001", "0.0.0.0:40001"} {
		if len(b.e.Receive(b.ifc, netip.MustParseAddrPort(src), false, good).Out) != 0 {
			t.Fatalf("probe for replay from %s", src)
		}
	}
	junk := make([]byte, PacketLen)
	for i := 0; i < 100000; i++ {
		rand.Read(junk)
		b.e.Receive(b.ifc, netip.AddrPortFrom(netip.AddrFrom4([4]byte{192, 168, 1, byte(i%200 + 30)}), 4000), false, junk)
	}
	b.clk.Add(time.Second) // the global bucket refills
	if len(b.e.Receive(b.ifc, a.bsrc, false, good).Out) != 1 {
		t.Fatal("the genuine beacon was not answered once")
	}
	if len(b.e.Receive(b.ifc, a.bsrc, false, good).Out) != 0 {
		t.Fatal("replay not detected after junk")
	}
}

// R8: no node sends more than it received; off-link spoofed sources get nothing.
func TestNoAmplification(t *testing.T) {
	a, b, _, _ := pair(t)
	for i := 0; i < 50; i++ {
		res := b.e.Receive(b.ifc, a.bsrc, false, bd(t, a))
		if total(res.Out) > PacketLen {
			t.Fatalf("answered %d bytes to one datagram", total(res.Out))
		}
	}
	m := newNode(t, "m", 5, "192.168.1.50", a.clk)
	know(m, b)
	victim := netip.MustParseAddrPort("203.0.113.9:53")
	spoof := m.ifc
	spoof.Addr = victim.Addr()
	if res := b.e.Receive(b.ifc, victim, false, bdi(t, m, spoof)); len(res.Out) != 0 {
		t.Fatal("probe sent to an off-link spoofed source")
	}
}

// R21: probe budget per device and per (device, source).
func TestProbeBudget(t *testing.T) {
	clk := &testClock{t: epoch0}
	b := newNode(t, "b", 2, "192.168.1.20", clk)
	m := newNode(t, "m", 5, "192.168.1.50", clk)
	know(m, b)
	probes := 0
	for i := 0; i < 30; i++ {
		spoof := m.ifc
		spoof.Addr = netip.AddrFrom4([4]byte{192, 168, 1, byte(100 + i)})
		src := netip.AddrPortFrom(spoof.Addr, 4000)
		probes += len(b.e.Receive(b.ifc, src, false, bdi(t, m, spoof)).Out)
	}
	if probes > 4 {
		t.Fatalf("%d probes in 30 s, budget is 4", probes)
	}
	// same (device, source): at most one per 30 s
	clk.Add(31 * time.Second)
	src := netip.MustParseAddrPort("192.168.1.150:4000")
	spoof := m.ifc
	spoof.Addr = src.Addr()
	n := 0
	for i := 0; i < 5; i++ {
		n += len(b.e.Receive(b.ifc, src, false, bdi(t, m, spoof)).Out)
	}
	if n != 1 {
		t.Fatalf("%d probes to one source, want 1", n)
	}
}

// helpers to craft probes the way a malicious contact would.
func craftProbe(t *testing.T, from, to *tnode, n, challenge [16]byte, src16 [16]byte) []byte {
	t.Helper()
	hsS, hsR := from.keys.Publics()[0], to.keys.Publics()[0]
	dh, err := from.keys.DH(hsS, hsR)
	if err != nil {
		t.Fatal(err)
	}
	pair := DerivePair(dh, hsS, hsR)
	e := Epoch(from.clk.Now())
	var plain [56]byte
	copy(plain[:16], n[:])
	copy(plain[16:32], challenge[:])
	var n2 [16]byte
	rand.Read(n2[:])
	p := SealPacket(KindProbe, Dir(hsS, hsR), TagKey(pair, e), SealKey(pair, e), hsS, hsR, n2, plain)
	return p[:]
}

// R24 (U1): one ack per beacon nonce, at most 4 acks per device per 30 s.
func TestAckBudget(t *testing.T) {
	clk := &testClock{t: epoch0}
	a := newNode(t, "a", 1, "192.168.1.10", clk)
	m := newNode(t, "m", 5, "192.168.1.50", clk)
	know(a, m)
	var ns [][16]byte
	for i := 0; i < 10; i++ {
		var n [16]byte
		copy(n[:], bd(t, a)[:16])
		ns = append(ns, n)
	}
	victim := netip.MustParseAddrPort("192.168.1.99:4000")
	acks := 0
	for i := 0; i < 20; i++ { // one nonce, new challenge each time
		var ch [16]byte
		rand.Read(ch[:])
		pkt := craftProbe(t, m, a, ns[0], ch, [16]byte{})
		acks += len(a.e.Receive(a.ifc, victim, true, pkt).Out)
		clk.Add(100 * time.Millisecond)
	}
	if acks > 1 {
		t.Fatalf("%d acks for one nonce, want <= 1", acks)
	}
	acks = 0
	for i := range ns {
		var ch [16]byte
		rand.Read(ch[:])
		acks += len(a.e.Receive(a.ifc, victim, true, craftProbe(t, m, a, ns[i], ch, [16]byte{})).Out)
		clk.Add(100 * time.Millisecond)
	}
	if acks > 4 {
		t.Fatalf("%d acks in 30 s, want <= 4", acks)
	}
}

// R9/R9b/R26: an ack counts only for a live challenge and only from the probed address and socket.
func TestAckOnlyFromProbedAddress(t *testing.T) {
	a, b, _, clk := pair(t)
	pr := b.e.Receive(b.ifc, a.bsrc, false, bd(t, a))
	if len(pr.Out) != 1 {
		t.Fatal("no probe")
	}
	ar := a.e.Receive(a.ifc, b.bsrc, true, pr.Out[0].Data)
	if len(ar.Out) != 1 {
		t.Fatal("no ack")
	}
	ack := ar.Out[0].Data
	for _, bad := range []string{"192.168.1.20:40010", "192.168.1.99:40001", "10.0.0.1:40001"} {
		r := b.e.Receive(b.ifc, netip.MustParseAddrPort(bad), true, ack)
		if len(r.Events) != 0 {
			t.Fatalf("ack from %s accepted", bad)
		}
	}
	r := b.e.Receive(b.ifc, a.bsrc, true, ack)
	if len(r.Events) == 0 {
		t.Fatal("honest ack from the beacon socket rejected")
	}
	if r2 := b.e.Receive(b.ifc, a.bsrc, true, ack); len(r2.Events) != 0 {
		t.Fatal("replayed ack accepted")
	}
	// R9: an ack after the challenge expired
	a2, b2, _, _ := pair(t)
	pr = b2.e.Receive(b2.ifc, a2.bsrc, false, bd(t, a2))
	if len(pr.Out) == 0 {
		t.Fatal("no probe")
	}
	ar = a2.e.Receive(a2.ifc, b2.bsrc, true, pr.Out[0].Data)
	if len(ar.Out) == 0 {
		t.Fatal("no ack")
	}
	clk.Add(0)
	b2.clk.Add(61 * time.Second)
	if r := b2.e.Receive(b2.ifc, a2.bsrc, true, ar.Out[0].Data); len(r.Events) != 0 {
		t.Fatal("ack after 60 s accepted")
	}
	// an ack nobody asked for
	rnd := make([]byte, PacketLen)
	rand.Read(rnd)
	if r := b.e.Receive(b.ifc, a.bsrc, true, rnd); len(r.Events)+len(r.Out) != 0 {
		t.Fatal("random unicast answered")
	}
}

// R11: dial limits.
func TestDialLimits(t *testing.T) {
	clk := &testClock{t: epoch0}
	a := newNode(t, "a", 1, "192.168.1.10", clk, PortSuite{3, 9001}, PortSuite{3, 9002}, PortSuite{3, 9003}, PortSuite{3, 9004}, PortSuite{3, 9005})
	b := newNode(t, "b", 2, "192.168.1.20", clk)
	know(a, b)
	l := newLink(a, b)
	l.run(a, a.e.Beacons(a.ifc))
	var ev *Event
	for i := range b.events {
		if b.events[i].Kind == EventDial {
			ev = &b.events[i]
		}
	}
	if ev == nil || len(ev.Ports) > MaxPorts {
		t.Fatalf("ports not capped: %+v", ev)
	}
	// a second exchange within 30 s gives no second dial
	b.events = nil
	clk.Add(5 * time.Second)
	l.run(a, a.e.Beacons(a.ifc))
	if b.count(EventDial) != 0 {
		t.Fatal("second dial within 30 s")
	}
	clk.Add(31 * time.Second)
	l.run(a, a.e.Beacons(a.ifc))
	if b.count(EventDial) != 1 {
		t.Fatal("dial not repeated after 30 s")
	}
}

// R16: epoch window.
func TestClockSkew(t *testing.T) {
	for phase := 0; phase < 600; phase += 37 {
		for _, tc := range []struct {
			skew time.Duration
			ok   bool
		}{{9 * time.Minute, true}, {-9 * time.Minute, true}, {21 * time.Minute, false}, {-21 * time.Minute, false}} {
			ca := &testClock{t: epoch0.Add(time.Duration(phase) * time.Second)}
			cb := &testClock{t: ca.t.Add(tc.skew)}
			a := newNode(t, "a", 1, "192.168.1.10", ca)
			b := newNode(t, "b", 2, "192.168.1.20", cb)
			know(a, b)
			got := len(b.e.Receive(b.ifc, a.bsrc, false, bd(t, a)).Out) == 1
			if got != tc.ok {
				t.Fatalf("phase %d skew %v: matched=%v want %v", phase, tc.skew, got, tc.ok)
			}
		}
	}
}

// R15: the previous hs key of the peer still matches.
func TestPairKeyAcrossHsRotation(t *testing.T) {
	clk := &testClock{t: epoch0}
	a := newNode(t, "a", 1, "192.168.1.10", clk)
	b := newNode(t, "b", 2, "192.168.1.20", clk)
	oldB := b.keys.Publics()[0]
	b.keys.privs = append(newTestKeys(t, 1).privs, b.keys.privs...) // b rotated: [new, old]
	newB := b.keys.Publics()[0]
	// a learned both keys from the card
	a.dir.set(Device{ID: b.id, HS: [][]byte{newB, oldB}, Active: clk.Now()})
	b.dir.set(Device{ID: a.id, HS: a.keys.Publics(), Active: clk.Now()})
	l := newLink(a, b)
	l.run(b, b.e.Beacons(b.ifc)) // b beacons with its new key
	if a.count(EventNearbyOn) != 1 {
		t.Fatal("new key not matched")
	}
	// b, before the rotation, with only the old key
	b2 := newNode(t, "b2", 2, "192.168.1.21", clk)
	b2.keys = &testKeys{privs: b.keys.privs[1:]}
	b2.e.cfg.Keys = b2.keys
	b2.dir.set(Device{ID: a.id, HS: a.keys.Publics(), Active: clk.Now()})
	a.events = nil
	l2 := newLink(a, b2)
	l2.run(b2, b2.e.Beacons(b2.ifc))
	if a.count(EventNearbyOn) != 1 {
		t.Fatal("old key not matched")
	}
}

// R19: muted devices get no slot and no answer.
func TestMuteContactNoSlotNoAnswer(t *testing.T) {
	a, b, l, _ := pair(t)
	a.dir.set(Device{ID: b.id, HS: b.keys.Publics(), Muted: true})
	if len(a.e.Beacons(a.ifc)) != 0 {
		t.Fatal("muted device beaconed")
	}
	b.events = nil
	a.dir.set(Device{ID: b.id, HS: b.keys.Publics(), Muted: true})
	l.run(b, b.e.Beacons(b.ifc))
	if len(a.events) != 0 {
		t.Fatal("beacon of a muted device answered")
	}
}

// R22: one slot per device, the 64 most recent.
func TestContactWithSeveralDevices(t *testing.T) {
	clk := &testClock{t: epoch0}
	a := newNode(t, "a", 1, "192.168.1.10", clk)
	var devs []Device
	for i := 0; i < 3; i++ {
		var id DeviceID
		id[0], id[1] = 7, byte(i)
		devs = append(devs, Device{ID: id, HS: newTestKeys(t, 1).Publics(), Active: clk.Now()})
	}
	a.dir.set(devs...)
	if n := len(a.e.Beacons(a.ifc)); n != 1 {
		t.Fatalf("3 devices: %d datagrams", n)
	}
	devs = nil
	for i := 0; i < 70; i++ {
		var id DeviceID
		id[0], id[1] = 8, byte(i)
		devs = append(devs, Device{ID: id, HS: newTestKeys(t, 1).Publics(), Active: clk.Now().Add(time.Duration(i) * time.Second)})
	}
	a.dir.set(devs...)
	if n := len(a.e.Beacons(a.ifc)); n != 8 {
		t.Fatalf("70 devices: %d datagrams, want 8 (cap 64)", n)
	}
}

// R30: tags follow the interface address handed in; link-local IPv6 matches.
func TestDualStackLinkLocalTag(t *testing.T) {
	clk := &testClock{t: epoch0}
	a := newNode(t, "a", 1, "fe80::1", clk)
	b := newNode(t, "b", 2, "fe80::2", clk)
	know(a, b)
	good := bd(t, a)
	if len(b.e.Receive(b.ifc, a.bsrc, false, good).Out) != 1 {
		t.Fatal("link-local tag did not match")
	}
	b2 := newNode(t, "b3", 3, "fe80::3", clk)
	know(a, b2)
	other := netip.MustParseAddrPort("[2001:db8::1]:40001")
	if len(b2.e.Receive(b2.ifc, other, false, good).Out) != 0 {
		t.Fatal("tag matched from another address of the host")
	}
}

func TestSweepNearbyOff(t *testing.T) {
	a, b, l, clk := pair(t)
	l.run(a, a.e.Beacons(a.ifc))
	if b.count(EventNearbyOn) != 1 {
		t.Fatal("not nearby")
	}
	clk.Add(60 * time.Second)
	if len(b.e.Sweep()) != 0 {
		t.Fatal("off too early")
	}
	clk.Add(40 * time.Second)
	ev := b.e.Sweep()
	if len(ev) != 1 || ev[0].Kind != EventNearbyOff || ev[0].Device != a.id {
		t.Fatalf("sweep: %+v", ev)
	}
}

func TestInterval(t *testing.T) {
	for i := 0; i < 2000; i++ {
		if d := Interval(rand.Reader, true); d < 5*time.Second || d > 15*time.Second {
			t.Fatalf("boosted %v", d)
		}
		if d := Interval(rand.Reader, false); d < 24*time.Second || d > 36*time.Second {
			t.Fatalf("steady %v", d)
		}
	}
}

// R10: flood from one source and from 1000 spoofed sources.
func TestFloodBounded(t *testing.T) {
	for _, spread := range []int{1, 1000} {
		a, b, l, clk := pair(t)
		junk := make([]byte, PacketLen)
		var m0, m1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m0)
		start := time.Now()
		for s := 0; s < 20; s++ {
			for i := 0; i < 10000; i++ {
				rand.Read(junk[:16])
				src := netip.AddrPortFrom(netip.AddrFrom4([4]byte{192, 168, byte(1 + (i%spread)/250), byte(1 + (i%spread)%250)}), 4000)
				b.e.Receive(b.ifc, src, false, junk)
			}
			clk.Add(time.Second)
		}
		cpu := time.Since(start)
		runtime.GC()
		runtime.ReadMemStats(&m1)
		st := b.e.Stats()
		through := st.NoMatch + st.Matched
		if bound := uint64(128*20 + 32 + 1); through > bound {
			t.Fatalf("spread %d: %d datagrams got through, global bound %d", spread, through, bound)
		}
		if spread == 1 {
			if bound := uint64(16*20 + 8 + 1); through > bound {
				t.Fatalf("one source: %d through, bound %d", through, bound)
			}
		}
		if grew := int64(m1.HeapAlloc) - int64(m0.HeapAlloc); grew > 2<<20 {
			t.Fatalf("heap grew by %d bytes", grew)
		}
		if cpu > 20*time.Second {
			t.Fatalf("flood took %v", cpu)
		}
		l.run(a, a.e.Beacons(a.ifc))
		if b.count(EventNearbyOn) != 1 {
			t.Fatalf("spread %d: legitimate pair not found after the flood", spread)
		}
	}
}

// R10b: one /64 holds the whole link.
func TestIPv6SameSlash64(t *testing.T) {
	clk := &testClock{t: epoch0}
	a := newNode(t, "a", 1, "fe80::1", clk)
	b := newNode(t, "b", 2, "fe80::2", clk)
	know(a, b)
	l := newLink(a, b)
	l.run(a, a.e.Beacons(a.ifc)) // matched once: b now reserves budget for a
	if b.count(EventNearbyOn) != 1 {
		t.Fatal("pair not found")
	}
	junk := make([]byte, PacketLen)
	for s := 0; s < 5; s++ {
		for i := 0; i < 10000; i++ {
			rand.Read(junk[:16])
			var raw [16]byte
			raw[0], raw[1] = 0xfe, 0x80
			raw[14], raw[15] = byte(i>>8), byte(i)
			if i%1000 == 0 { // a neighbour at 16/s sustained is just one source
				raw[14], raw[15] = 0, 5
			}
			b.e.Receive(b.ifc, netip.AddrPortFrom(netip.AddrFrom16(raw), 4000), false, junk)
		}
		clk.Add(time.Second)
	}
	st := b.e.Stats()
	if st.AggregateLimit == 0 {
		t.Fatal("the /64 aggregate cap never applied")
	}
	b.events = nil
	clk.Add(40 * time.Second) // the dial and probe limiters have run out
	l.run(a, a.e.Beacons(a.ifc))
	if b.count(EventNearbyOn) != 1 {
		t.Fatal("a recently matched peer starved by the flood")
	}
	// a neighbour sending 16 datagrams/s does not starve a new pair
	c := newNode(t, "c", 3, "fe80::3", clk)
	know(c, b)
	for i := 0; i < 16; i++ {
		rand.Read(junk[:16])
		b.e.Receive(b.ifc, netip.MustParseAddrPort("[fe80::99]:4000"), false, junk)
	}
	l2 := newLink(c, b)
	l2.run(c, c.e.Beacons(c.ifc))
	if b.count(EventNearbyOn) < 2 {
		t.Fatal("a new pair is starved by one neighbour")
	}
	_ = math.Pi
}

// An ack that is valid under K_pair but answers another challenge (an earlier probe of the same pair) is
// rejected: the challenge makes an ack bound to the probe it answers (auto-lan.md §4.4, §13 T5).
func TestAckWithAnotherChallengeIsRejected(t *testing.T) {
	a, b, _, clk := pair(t)
	pr1 := b.e.Receive(b.ifc, a.bsrc, false, bd(t, a))
	if len(pr1.Out) != 1 {
		t.Fatal("no first probe")
	}
	ack1 := a.e.Receive(a.ifc, b.bsrc, true, pr1.Out[0].Data)
	if len(ack1.Out) != 1 {
		t.Fatal("no first ack")
	}
	// the first ack is held back; a second round makes a second challenge pending for the same address
	clk.Add(31 * time.Second)
	pr2 := b.e.Receive(b.ifc, a.bsrc, false, bd(t, a))
	if len(pr2.Out) != 1 {
		t.Fatal("no second probe")
	}
	before := b.e.Stats().BadAck
	res := b.e.Receive(b.ifc, a.bsrc, true, ack1.Out[0].Data)
	if len(res.Events) != 0 {
		t.Fatal("an ack of an earlier challenge was accepted")
	}
	if b.e.Stats().BadAck != before+1 {
		t.Fatal("the wrong challenge was not counted")
	}
}

// R20: a contact whose node does not run the feature never answers; nothing is shown for it and its traffic is ignored.
func TestOldNodeIgnores(t *testing.T) {
	a, b, _, _ := pair(t)
	for i := 0; i < 5; i++ {
		if outs := a.e.Beacons(a.ifc); len(outs) != 1 {
			t.Fatal("beacon")
		}
		a.clk.Add(time.Minute)
	}
	if len(a.e.Sweep()) != 0 || a.count(EventNearbyOn) != 0 {
		t.Fatal("a nearby mark without an answer")
	}
	// the old node does send other UDP to the port: random bytes of any length are ignored
	junk := make([]byte, PacketLen)
	rand.Read(junk)
	for _, uni := range []bool{false, true} {
		if res := a.e.Receive(a.ifc, b.bsrc, uni, junk); len(res.Out) != 0 || len(res.Events) != 0 {
			t.Fatal("junk from a node without the feature was answered")
		}
	}
}
