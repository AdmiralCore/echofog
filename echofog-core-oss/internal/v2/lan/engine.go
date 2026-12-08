package lan

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"net/netip"
	"sort"
	"sync"
	"time"
)

// Bounds and budgets of auto-lan.md §5.1, §7.
const (
	epochWindow     = 3 // e-1, e, e+1
	challengeLife   = 60 * time.Second
	sentNonceLife   = 60 * time.Second
	sentNonceCap    = 1024
	replayCap       = 4096
	sourceCap       = 1024
	aggregateCap    = 64
	matchedCap      = 256
	matchedLife     = 10 * time.Minute
	pendingCap      = 64
	pairProbeCap    = 1024
	dialSrcCap      = 256
	probeWindow     = 30 * time.Second
	probesPerDevice = 4
	acksPerDevice   = 4
	dialWindow      = 30 * time.Second
	nearbyLife      = 90 * time.Second
	sourceRate      = 16.0
	sourceBurst     = 8.0
	aggregateRate   = 64.0
	aggregateBurst  = 16.0
	reserveRate     = 32.0
	reserveBurst    = 16.0
	globalRate      = 128.0
	globalBurst     = 32.0
	probeDelayMax   = time.Second
	groupSpacing    = 150 * time.Millisecond
	groupJitter     = 50 * time.Millisecond
	higherIDDelay   = 5 * time.Second
)

// combo is the pair key of one (own hs key, peer hs key) pair with its epoch keys for e-1, e, e+1.
type combo struct {
	hsPeer, hsOwn []byte
	tag, seal     [epochWindow][32]byte
	dirIn, dirOut byte
}

type kdev struct {
	id     DeviceID
	active time.Time
	combos []combo
}

type keyring struct {
	devs   []*kdev
	byID   map[DeviceID]*kdev
	epoch  uint64
	fp     [32]byte
	valid  bool
	ver    uint64
	hasVer bool
}

func (k *keyring) wipe() {
	for _, d := range k.devs {
		for i := range d.combos {
			c := &d.combos[i]
			c.tag, c.seal = [epochWindow][32]byte{}, [epochWindow][32]byte{}
		}
	}
	*k = keyring{}
}

func (k *keyring) count() int {
	n := 0
	for _, d := range k.devs {
		n += len(d.combos)
	}
	return n
}

type sentRec struct {
	at    time.Time
	iface int
	acked map[DeviceID]bool
}

type pendKey struct {
	iface int
	to    netip.AddrPort
}

type pend struct {
	dev       DeviceID
	challenge [16]byte
	at        time.Time
}

type probeKey struct {
	dev DeviceID
	src netip.Addr
}

// Engine is the sans-IO core of §4–§7. It is safe for concurrent use.
type Engine struct {
	cfg Config

	mu     sync.Mutex
	closed bool
	ring   keyring

	// listener gates (§7.3)
	sources *lru[netip.Addr, *bucket]
	aggs    *lru[netip.Prefix, *bucket]
	reserve *bucket
	global  *bucket
	matched *lru[netip.Addr, time.Time]
	replay  *lru[[16]byte, struct{}]

	// sender state
	sent     map[[16]byte]*sentRec
	sentQ    [][16]byte
	ackTimes map[DeviceID][]time.Time

	// prober state
	pending    *lru[pendKey, *pend]
	pairProbe  *lru[probeKey, time.Time]
	probeTimes map[DeviceID][]time.Time
	dialDev    map[DeviceID]time.Time
	dialSrc    *lru[netip.Addr, time.Time]

	nearby map[DeviceID]time.Time
	st     Stats
}

// NewEngine checks the config and returns an engine.
func NewEngine(cfg Config) (*Engine, error) {
	if cfg.Directory == nil || cfg.Keys == nil || cfg.Env.Now == nil || cfg.Env.Rand == nil {
		return nil, errors.New("lan: directory, keys, clock and randomness are required")
	}
	e := &Engine{cfg: cfg}
	e.reset(cfg.Env.Now())
	return e, nil
}

func (e *Engine) reset(now time.Time) {
	e.ring.wipe()
	e.sources = newLRU[netip.Addr, *bucket](sourceCap)
	e.aggs = newLRU[netip.Prefix, *bucket](aggregateCap)
	e.reserve = newBucket(reserveRate, reserveBurst, now)
	e.global = newBucket(globalRate, globalBurst, now)
	e.matched = newLRU[netip.Addr, time.Time](matchedCap)
	e.replay = newLRU[[16]byte, struct{}](replayCap)
	e.sent = map[[16]byte]*sentRec{}
	e.sentQ = nil
	e.ackTimes = map[DeviceID][]time.Time{}
	e.pending = newLRU[pendKey, *pend](pendingCap)
	e.pairProbe = newLRU[probeKey, time.Time](pairProbeCap)
	e.probeTimes = map[DeviceID][]time.Time{}
	e.dialDev = map[DeviceID]time.Time{}
	e.dialSrc = newLRU[netip.Addr, time.Time](dialSrcCap)
	e.nearby = map[DeviceID]time.Time{}
}

// Reset drops every key and every cache at once (§8: a mode change leaves no state behind).
func (e *Engine) Reset() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.reset(e.cfg.Env.Now())
}

// Close resets the engine for good.
func (e *Engine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	e.reset(e.cfg.Env.Now())
}

// Stats returns a copy of the drop counters.
func (e *Engine) Stats() Stats {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.st
}

func (e *Engine) cachedKeys() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ring.count()
}

// HasDevices reports whether the beacon set is not empty (§4.1: with no contact nothing is opened or sent).
func (e *Engine) HasDevices() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return !e.closed && len(e.ringLocked(e.cfg.Env.Now()).devs) > 0
}

// Has reports whether the device is in the beacon set now: not blocked, removed or muted.
func (e *Engine) Has(id DeviceID) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return !e.closed && e.ringLocked(e.cfg.Env.Now()).byID[id] != nil
}

func (e *Engine) now() time.Time { return e.cfg.Env.Now() }

// ---- key ring ----

func fingerprint(devs []Device, own [][]byte) [32]byte {
	h := sha256.New()
	for _, o := range own {
		h.Write(o)
	}
	for _, d := range devs {
		h.Write(d.ID[:])
		if d.Muted {
			h.Write([]byte{1})
		} else {
			h.Write([]byte{0})
		}
		for _, k := range d.HS {
			h.Write(k)
		}
		h.Write([]byte{0xff})
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

// ringLocked returns the key ring for the current epoch, rebuilding it when the directory, the own
// keys or the epoch changed.
func (e *Engine) ringLocked(now time.Time) *keyring {
	// A directory that knows its version (the node's, whose lookups read storage) is read only when the
	// version or the epoch changed; one that does not is read on every call (§7.3 cost).
	var ver uint64
	vd, versioned := e.cfg.Directory.(interface{ Version() uint64 })
	if versioned {
		ver = vd.Version()
		if e.ring.valid && e.ring.hasVer && e.ring.ver == ver && e.ring.epoch == Epoch(now) {
			return &e.ring
		}
	}
	devs := e.cfg.Directory.Devices()
	own := e.cfg.Keys.Publics()
	if len(own) > 2 {
		own = own[:2]
	}
	sort.SliceStable(devs, func(i, j int) bool {
		if !devs[i].Active.Equal(devs[j].Active) {
			return devs[i].Active.After(devs[j].Active)
		}
		return string(devs[i].ID[:]) < string(devs[j].ID[:])
	})
	ep := Epoch(now)
	fp := fingerprint(devs, own)
	if e.ring.valid && e.ring.fp == fp && e.ring.epoch == ep {
		e.ring.ver, e.ring.hasVer = ver, versioned
		return &e.ring
	}
	e.ring.wipe()
	e.ring = keyring{byID: map[DeviceID]*kdev{}, epoch: ep, fp: fp, valid: true, ver: ver, hasVer: versioned}
	for _, d := range devs {
		if d.Muted || len(d.HS) == 0 || len(e.ring.devs) >= MaxDevices {
			continue
		}
		kd := &kdev{id: d.ID, active: d.Active}
		peers := d.HS
		if len(peers) > 2 {
			peers = peers[:2]
		}
		for _, o := range own {
			for _, p := range peers {
				dh, err := e.cfg.Keys.DH(o, p)
				if err != nil {
					continue
				}
				c := combo{hsPeer: append([]byte(nil), p...), hsOwn: append([]byte(nil), o...), dirIn: Dir(p, o), dirOut: Dir(o, p)}
				pair := DerivePair(dh, o, p)
				for i := range dh {
					dh[i] = 0
				}
				for i := 0; i < epochWindow; i++ {
					ee := ep + uint64(i) - 1 // ep-1, ep, ep+1
					c.tag[i], c.seal[i] = TagKey(pair, ee), SealKey(pair, ee)
				}
				pair = [32]byte{}
				kd.combos = append(kd.combos, c)
			}
		}
		if len(kd.combos) == 0 {
			continue
		}
		e.ring.devs = append(e.ring.devs, kd)
		e.ring.byID[kd.id] = kd
	}
	return &e.ring
}

// ---- sender ----

// Beacons returns the datagrams of one tick for the interface: every group of 8 devices of the
// beacon set, spread over the first 1.2 s (§4.1). With no device it returns nothing.
func (e *Engine) Beacons(ifc Iface) []Out {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || !ifc.Addr.IsValid() {
		return nil
	}
	now := e.now()
	ring := e.ringLocked(now)
	if len(ring.devs) == 0 {
		return nil
	}
	src16 := ifc.Addr.Unmap().As16()
	var outs []Out
	for g := 0; g*SlotsPerBeacon < len(ring.devs); g++ {
		lo, hi := g*SlotsPerBeacon, min((g+1)*SlotsPerBeacon, len(ring.devs))
		var n [16]byte
		e.fill(n[:])
		var slots [SlotsPerBeacon][8]byte
		for i := range slots {
			e.fill(slots[i][:]) // dummies; real tags overwrite below
		}
		perm := e.perm(SlotsPerBeacon)
		for i, d := range ring.devs[lo:hi] {
			c := &d.combos[0]
			slots[perm[i]] = BeaconTag(c.tag[1], c.dirOut, src16, n)
		}
		var pad [16]byte
		e.fill(pad[:])
		pkt := AssembleBeacon(n, slots, pad)
		delay := time.Duration(g)*groupSpacing + randDuration(e.cfg.Env.Rand, 0, groupJitter-1)
		outs = append(outs, Out{Iface: ifc.Index, Multicast: true, Delay: delay, Data: pkt[:]})
		e.noteSent(n, ifc.Index, now)
	}
	return outs
}

func (e *Engine) fill(b []byte) {
	for i := 0; i < len(b); i += 8 {
		var w [8]byte
		binary.BigEndian.PutUint64(w[:], randUint64(e.cfg.Env.Rand))
		copy(b[i:], w[:])
	}
}

func (e *Engine) perm(n int) []int {
	p := make([]int, n)
	for i := range p {
		p[i] = i
	}
	for i := n - 1; i > 0; i-- {
		j := int(randUint64(e.cfg.Env.Rand) % uint64(i+1))
		p[i], p[j] = p[j], p[i]
	}
	return p
}

func (e *Engine) noteSent(n [16]byte, iface int, now time.Time) {
	for len(e.sentQ) > 0 && (len(e.sentQ) >= sentNonceCap || now.Sub(e.sent[e.sentQ[0]].at) > sentNonceLife) {
		delete(e.sent, e.sentQ[0])
		e.sentQ = e.sentQ[1:]
	}
	e.sent[n] = &sentRec{at: now, iface: iface, acked: map[DeviceID]bool{}}
	e.sentQ = append(e.sentQ, n)
}

// ---- listener ----

func normAddr(a netip.Addr) netip.Addr { return a.Unmap().WithZone("") }

// onLink reports whether a is a directly attached address of the interface (§5.2).
func onLink(ifc Iface, a netip.Addr) bool {
	a = normAddr(a)
	if !a.IsValid() || a.IsUnspecified() || a.IsLoopback() || a.IsMulticast() {
		return false
	}
	for _, p := range ifc.Prefixes {
		if p.Contains(a) {
			return true
		}
	}
	return a.Is6() && a.IsLinkLocalUnicast() && ifc.Addr.Is6() && ifc.Addr.IsLinkLocalUnicast()
}

func (e *Engine) gate(src netip.Addr, now time.Time) (ok bool) {
	b, found := e.sources.Get(src)
	if !found {
		b = newBucket(sourceRate, sourceBurst, now)
		e.sources.Put(src, b)
	}
	if !b.allow(now) {
		e.st.SourceLimit++
		return false
	}
	// known peers keep a reserved budget (§7.3 3c)
	if t, known := e.matched.Peek(src); known && now.Sub(t) < matchedLife {
		if e.reserve.allow(now) {
			return true
		}
	}
	if src.Is6() {
		pfx, _ := src.Prefix(64)
		ab, found := e.aggs.Get(pfx)
		if !found {
			ab = newBucket(aggregateRate, aggregateBurst, now)
			e.aggs.Put(pfx, ab)
		}
		if !ab.allow(now) {
			e.st.AggregateLimit++
			return false
		}
	}
	if !e.global.allow(now) {
		e.st.GlobalLimit++
		return false
	}
	return true
}

func (e *Engine) noteMatched(src netip.Addr, now time.Time) { e.matched.Put(src, now) }

// Receive handles one datagram that arrived on ifc from the observed source. unicast is true for
// datagrams that came to the beacon socket (probes and acks), false for the multicast listener.
func (e *Engine) Receive(ifc Iface, from netip.AddrPort, unicast bool, data []byte) Result {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return Result{}
	}
	if len(data) != PacketLen {
		e.st.BadLength++
		return Result{}
	}
	now := e.now()
	src := normAddr(from.Addr())
	if !src.IsValid() {
		e.st.OffLink++
		return Result{}
	}
	if !e.gate(src, now) {
		return Result{}
	}
	if !unicast {
		return e.beaconLocked(ifc, from, src, data, now)
	}
	if res, ok := e.ackLocked(ifc, from, src, data, now); ok {
		return res
	}
	return e.probeLocked(ifc, from, src, data, now)
}

func (e *Engine) beaconLocked(ifc Iface, from netip.AddrPort, src netip.Addr, data []byte, now time.Time) Result {
	if !onLink(ifc, src) {
		e.st.OffLink++
		return Result{}
	}
	ring := e.ringLocked(now)
	var n [16]byte
	copy(n[:], data[:16])
	src16 := src.As16()
	var dev *kdev
	var cmb *combo
	var ei int
	for _, d := range ring.devs {
		for ci := range d.combos {
			c := &d.combos[ci]
			for i := 0; i < epochWindow; i++ {
				want := BeaconTag(c.tag[i], c.dirIn, src16, n)
				for s := 0; s < SlotsPerBeacon; s++ {
					if subtle.ConstantTimeCompare(want[:], data[16+8*s:24+8*s]) == 1 && dev == nil {
						dev, cmb, ei = d, c, i
					}
				}
			}
		}
	}
	if dev == nil {
		e.st.NoMatch++
		return Result{}
	}
	if _, seen := e.replay.Get(n); seen {
		e.st.Replay++
		return Result{}
	}
	e.replay.Put(n, struct{}{})
	e.st.Matched++
	e.noteMatched(src, now)

	pk := probeKey{dev.id, src}
	if t, ok := e.pairProbe.Peek(pk); ok && now.Sub(t) < probeWindow {
		e.st.ProbeBudget++
		return Result{}
	}
	pts := recent(e.probeTimes[dev.id], now, probeWindow)
	if len(pts) >= probesPerDevice {
		e.probeTimes[dev.id] = pts
		e.st.ProbeBudget++
		return Result{}
	}
	e.probeTimes[dev.id] = append(pts, now)
	e.pairProbe.Put(pk, now)

	var chal, n2 [16]byte
	e.fill(chal[:])
	e.fill(n2[:])
	var plain [56]byte
	copy(plain[:16], n[:])
	copy(plain[16:32], chal[:])
	// the probe is sealed with the epoch the beacon matched, so a skewed peer can open it
	pkt := SealPacket(KindProbe, cmb.dirOut, cmb.tag[ei], cmb.seal[ei], cmb.hsOwn, cmb.hsPeer, n2, plain)
	e.pending.Put(pendKey{ifc.Index, from}, &pend{dev: dev.id, challenge: chal, at: now})
	e.st.ProbesSent++
	return Result{Out: []Out{{Iface: ifc.Index, To: from, Delay: randDuration(e.cfg.Env.Rand, 0, probeDelayMax), Data: pkt[:]}}}
}

// ackLocked tries the datagram as the ack of a probe this node sent to from.
func (e *Engine) ackLocked(ifc Iface, from netip.AddrPort, src netip.Addr, data []byte, now time.Time) (Result, bool) {
	key := pendKey{ifc.Index, from}
	p, ok := e.pending.Peek(key)
	if !ok {
		return Result{}, false
	}
	if now.Sub(p.at) > challengeLife {
		e.pending.Delete(key)
		return Result{}, false
	}
	kd := e.ringLocked(now).byID[p.dev]
	if kd == nil {
		return Result{}, false
	}
	for ci := range kd.combos {
		c := &kd.combos[ci]
		for i := 0; i < epochWindow; i++ {
			plain, ok := OpenPacket(KindAck, c.dirIn, c.tag[i], c.seal[i], c.hsPeer, c.hsOwn, data)
			if !ok {
				continue
			}
			if subtle.ConstantTimeCompare(plain[:16], p.challenge[:]) != 1 {
				e.st.BadAck++
				return Result{}, true
			}
			e.pending.Delete(key)
			e.st.AcksAccepted++
			return e.acceptAck(ifc, src, kd, plain, now), true
		}
	}
	return Result{}, false
}

func (e *Engine) acceptAck(ifc Iface, src netip.Addr, kd *kdev, plain [56]byte, now time.Time) Result {
	e.pairProbe.Delete(probeKey{kd.id, src})
	e.noteMatched(src, now)
	e.nearby[kd.id] = now
	res := Result{Events: []Event{{Kind: EventNearbyOn, Device: kd.id, Iface: ifc.Index, Addr: src, Zone: ifc.Zone}}}
	count := int(plain[16])
	if count == 0 || count > MaxPorts || 17+4*count > len(plain) {
		e.st.BadAck++
		return res
	}
	if !onLink(ifc, src) {
		e.st.OffLink++
		return res
	}
	ports := make([]PortSuite, 0, count)
	for i := 0; i < count; i++ {
		o := 17 + 4*i
		ports = append(ports, PortSuite{Suite: binary.BigEndian.Uint16(plain[o:]), Port: binary.BigEndian.Uint16(plain[o+2:])})
		if ports[i].Port == 0 {
			e.st.BadAck++
			return res
		}
	}
	if t, ok := e.dialDev[kd.id]; ok && now.Sub(t) < dialWindow {
		e.st.DialLimit++
		return res
	}
	if t, ok := e.dialSrc.Peek(src); ok && now.Sub(t) < dialWindow {
		e.st.DialLimit++
		return res
	}
	e.dialDev[kd.id] = now
	e.dialSrc.Put(src, now)
	delay := time.Duration(0)
	if string(e.cfg.Self[:]) > string(kd.id[:]) {
		delay = higherIDDelay
	}
	res.Events = append(res.Events, Event{Kind: EventDial, Device: kd.id, Iface: ifc.Index, Addr: src, Zone: ifc.Zone, Ports: ports, Delay: delay})
	return res
}

// probeLocked tries the datagram as a probe answering one of this node's beacons.
func (e *Engine) probeLocked(ifc Iface, from netip.AddrPort, src netip.Addr, data []byte, now time.Time) Result {
	if len(e.sent) == 0 {
		e.st.BadProbe++
		return Result{}
	}
	if !onLink(ifc, src) {
		e.st.OffLink++
		return Result{}
	}
	ring := e.ringLocked(now)
	for _, kd := range ring.devs {
		for ci := range kd.combos {
			c := &kd.combos[ci]
			for i := 0; i < epochWindow; i++ {
				plain, ok := OpenPacket(KindProbe, c.dirIn, c.tag[i], c.seal[i], c.hsPeer, c.hsOwn, data)
				if !ok {
					continue
				}
				return e.answerProbe(ifc, from, src, kd, c, i, plain, now)
			}
		}
	}
	e.st.BadProbe++
	return Result{}
}

func (e *Engine) answerProbe(ifc Iface, from netip.AddrPort, src netip.Addr, kd *kdev, c *combo, ei int, plain [56]byte, now time.Time) Result {
	var n [16]byte
	copy(n[:], plain[:16])
	rec, ok := e.sent[n]
	if !ok || now.Sub(rec.at) > sentNonceLife || rec.iface != ifc.Index {
		e.st.BadProbe++
		return Result{}
	}
	if rec.acked[kd.id] {
		e.st.AckBudget++
		return Result{}
	}
	ats := recent(e.ackTimes[kd.id], now, probeWindow)
	if len(ats) >= acksPerDevice {
		e.ackTimes[kd.id] = ats
		e.st.AckBudget++
		return Result{}
	}
	rec.acked[kd.id] = true
	e.ackTimes[kd.id] = append(ats, now)

	var ap [56]byte
	copy(ap[:16], plain[16:32]) // the challenge
	var ports []PortSuite
	if e.cfg.Ports != nil {
		ports = e.cfg.Ports()
	}
	if len(ports) > MaxPorts {
		ports = ports[:MaxPorts]
	}
	ap[16] = byte(len(ports))
	for i, p := range ports {
		binary.BigEndian.PutUint16(ap[17+4*i:], p.Suite)
		binary.BigEndian.PutUint16(ap[19+4*i:], p.Port)
	}
	var n2 [16]byte
	e.fill(n2[:])
	pkt := SealPacket(KindAck, c.dirOut, c.tag[ei], c.seal[ei], c.hsOwn, c.hsPeer, n2, ap)
	e.st.AcksSent++
	e.noteMatched(src, now)
	e.nearby[kd.id] = now
	return Result{
		Out:    []Out{{Iface: ifc.Index, To: from, Data: pkt[:]}},
		Events: []Event{{Kind: EventNearbyOn, Device: kd.id, Iface: ifc.Index, Addr: src, Zone: ifc.Zone}},
	}
}

// Sweep returns EventNearbyOff for devices not heard for 90 s and forgets them.
func (e *Engine) Sweep() []Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	var out []Event
	for id, t := range e.nearby {
		if now.Sub(t) >= nearbyLife {
			out = append(out, Event{Kind: EventNearbyOff, Device: id})
			delete(e.nearby, id)
		}
	}
	return out
}
