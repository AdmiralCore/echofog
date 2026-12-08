package call

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// STREAM-SIM-1c: the carrier of every copy (simCarrier) and the room's pressure seam. Checks of the
// model; the comparison with STREAM-LOAD-2-final is TestStreamSim_Load2Carrier (-streamsim).

// A steady stream sets the floor; a burst on top of it waits in the queue and leaves at 1.25 x the
// offered rate after the first dozen datagrams, and what does not fit the queue is dropped.
func TestStreamSim_CarrierPacesABurstAndDropsTheOverflow(t *testing.T) {
	c := &simCarrier{}
	const size = 1324
	now := int64(0)
	early := 0
	for ; now < 4_000_000; now += 1000 { // 1324 bytes a millisecond: 1.324 MB/s offered
		_, ok := c.depart(now, size)
		if !ok {
			// the floor lags a new offer by its slots: a stream starting at once overflows the queue
			// until the floor is past it (BBR's startup, not modeled, would let it out)
			require.Less(t, now, int64(2_000_000), "past two seconds the floor carries the offer")
			early++
		}
	}
	assert.Positive(t, early, "a sudden offer overflows the floor's first slots")
	offered := c.rate
	assert.InDelta(t, 1_324_000*float64(size-simCarrierOuter)/size, offered, 0.02*offered, "the offered rate counts what mux hands over")

	var deps []int64
	drops := 0
	for range 200 {
		at, ok := c.depart(now, size)
		if !ok {
			drops++
			continue
		}
		deps = append(deps, at)
	}
	assert.LessOrEqual(t, len(deps), simCarrierQueue+simFloorBurst/simFloorSize,
		"the queue holds at most quicx's and quic-go's datagrams, past the pacer's burst that left at once")
	assert.Equal(t, 200-len(deps), drops)
	assert.Positive(t, drops)
	assert.True(t, slices.IsSorted(deps), "first in, first out")

	// past the burst the queue drains at the floor's pace
	span := float64(deps[len(deps)-1] - deps[0])
	want := float64(len(deps))*size - simFloorBurst
	got := span / 1e6 * simFloorHeadroom * offered
	assert.InDelta(t, want, got, 0.1*want, "drained at 1.25 x the offered rate")
}

// The stand's wiring: the carrier never blocks the outbox (quicx SendDatagram drops instead), so
// the rate control's own queue stays clean while the carrier and the tbf drop (STREAM-LOAD-2-final:
// ob_dropped 0 in all six 0.8x runs). CarrierPressure is the counterfactual: the carrier's drops are
// the room's.
func TestStreamSim_CarrierPressureWiring(t *testing.T) {
	rig := newSimRig(t)
	sc := simLoad2Cell1080(t, 1)
	sc.Seconds, sc.Changes, sc.ReleaseAtS = 40, nil, 0
	sc.Carrier = true
	r := runSim(rig, sc)
	assert.Zero(t, r.QueueDrops, "the stand's outbox never sees the carrier")
	assert.Positive(t, float64(r.CarrierDrops)+r.egressDrops(), "the limit drops somewhere")

	sc.CarrierPressure = true
	r = runSim(rig, sc)
	assert.Positive(t, r.QueueDrops, "the counterfactual: the carrier's drops reach the rate control")
	// read at the last rate tick: drops after it are not in yet
	assert.LessOrEqual(t, r.QueueDrops, uint64(r.CarrierDropsOut), "the broadcaster's own carriers only")

	rig.cm.mu.Lock()
	assert.Nil(t, rig.cm.activeRoom.pressure, "the run leaves the room as it found it")
	rig.cm.mu.Unlock()
}

func TestStreamSim_CarrierSameSeedSameRun(t *testing.T) {
	rig := newSimRig(t)
	sc := simLoad2Cell4K(t, 3)
	sc.Seconds, sc.Carrier = 40, true
	a, b := runSim(rig, sc), runSim(rig, sc)
	assert.Equal(t, a.Rates, b.Rates)
	assert.Equal(t, a.CarrierDrops, b.CarrierDrops)
}

// ---------------------------------------------------------------- the carrier

// simCarrier is one noise3 connection from a node to a child (internal/v2/carrier/quicx), as the
// code has it; the sizes and rates are the code's constants, not fitted:
//
//   - the best-effort queue: quicx's own (datagramQueue, 64) in front of quic-go's (64,
//     third_party/quic-go datagram_queue.go), which blocks the first with one more in hand;
//     quicx.SendDatagram never blocks, so a full queue drops the datagram inside the carrier and
//     the outbox goes on; mux counts the datagram as offered before (session.go sendDatagramOn);
//   - the pacer of mediaFloor (quicx/mediafloor.go): 1.25 x the media offered, the offer averaged
//     over 250 ms slots that halve each slot (offeredRate), a burst of 12 datagrams of 1200 bytes,
//     no floor before the first slot or below 1 kB/s (BBR's startup lets those out);
//   - not modeled: BBR underneath (it is OR'ed with the floor, so it can only let more out), the
//     floor's window of two round trips, acknowledgements; a datagram's departure is set when it
//     is queued, at the floor of that moment (the real pacer reads the floor again at each send).
const (
	simCarrierQueue  = 64 + 64 + 1
	simFloorHeadroom = 1.25
	simFloorSlotUs   = int64(250_000)
	simFloorSize     = 1200
	simFloorBurst    = 12 * simFloorSize
	// what of simCarrierB (an estimate) is outside the datagram mux offers: QUIC ~30, UDP/IPv4 28,
	// Ethernet 14
	simCarrierOuter = 30 + 28 + 14
	simCarrierLink  = 28 + 14 // of those, outside the QUIC packet the pacer counts
)

type simCarrier struct {
	deps    []int64 // departures of the datagrams queued, first in first out
	slotAt  int64
	bytes   float64
	rate    float64 // offered, bytes per second
	started bool
	tokens  float64
	last    int64
	paced   bool
}

// roll is offeredRate.roll.
func (c *simCarrier) roll(now int64) {
	if !c.started {
		c.started, c.slotAt = true, now
		return
	}
	for n := 0; now-c.slotAt >= simFloorSlotUs; n++ {
		c.rate = 0.5*c.rate + 0.5*c.bytes*1e6/float64(simFloorSlotUs)
		c.bytes = 0
		if c.rate < 1000 {
			c.rate = 0
		}
		c.slotAt += simFloorSlotUs
		if n >= 16 {
			c.rate, c.slotAt = 0, now
			break
		}
	}
}

// depart queues a datagram of wire bytes at now and returns when it leaves for the egress, or
// false when the queue is full.
func (c *simCarrier) depart(now int64, wire int) (int64, bool) {
	i := 0
	for i < len(c.deps) && c.deps[i] <= now {
		i++
	}
	c.deps = c.deps[i:]
	c.roll(now)
	c.bytes += float64(wire - simCarrierOuter) // mux offers before it hands the datagram over
	if len(c.deps) >= simCarrierQueue {
		return 0, false
	}
	t := now
	if n := len(c.deps); n > 0 {
		t = max(t, c.deps[n-1])
	}
	if rate := simFloorHeadroom * c.rate / 1e6; rate > 0 { // bytes per µs
		if !c.paced {
			c.paced, c.tokens, c.last = true, simFloorBurst, t
		}
		if t > c.last {
			c.tokens = min(c.tokens+rate*float64(t-c.last), simFloorBurst)
			c.last = t
		}
		if c.tokens < simFloorSize {
			wait := min(int64((simFloorSize-c.tokens)/rate)+1, simFloorSlotUs) // TimeUntilSend's cap
			t += wait
			c.tokens, c.last = min(c.tokens+rate*float64(wait), simFloorBurst), t
		}
		c.tokens = max(c.tokens-float64(wire-simCarrierLink), -simFloorBurst) // the QUIC packet
	}
	c.deps = append(c.deps, t)
	return t, true
}

// emit sends a datagram from a node to a child: over its carrier (simScenario.Carrier), then the
// egress; arr is what arrives.
func (s *simRun) emit(now int64, from, to, wire int, arr *simEv) {
	if !s.sc.Carrier {
		if at, ok := s.carry(now, from, to, wire); ok {
			s.at(at, arr)
		}
		return
	}
	nd := s.nodes[from]
	if nd.cars == nil {
		nd.cars = map[int]*simCarrier{}
	}
	c := nd.cars[to]
	if c == nil {
		c = &simCarrier{}
		nd.cars[to] = c
	}
	at, ok := c.depart(now, wire)
	if !ok {
		s.res.CarrierDrops++
		if from == 0 {
			s.res.CarrierDropsOut++
		}
		return
	}
	s.at(at, &simEv{kind: evWire, node: from, peer: to, n: wire, next: arr})
}

// pressure is the room's pressure in a run with carriers: the outbox's, which the carrier never
// blocks (zero), or, as a counterfactual, the drops of the broadcaster's own carriers.
func (s *simRun) pressure() (uint64, int) {
	if s.sc.CarrierPressure {
		s.res.QueueDrops = uint64(s.res.CarrierDropsOut)
	}
	return s.res.QueueDrops, 0
}

// queueDelay is the delay of the broadcaster's send queue as the rate control reads it: with carriers, how long the
// last datagram queued for every child waits to leave (the least over the children, as the outbox reports it);
// without them the model has no send queue.
func (s *simRun) queueDelay() time.Duration {
	if !s.sc.Carrier || len(s.nodes) == 0 {
		return 0
	}
	nd := s.nodes[0]
	least := int64(-1)
	for _, k := range nd.kids {
		var wait int64
		if c := nd.cars[k]; c != nil && len(c.deps) > 0 {
			wait = max(c.deps[len(c.deps)-1]-s.nowUs, 0)
		}
		if least < 0 || wait < least {
			least = wait
		}
	}
	return time.Duration(max(least, 0)) * time.Microsecond
}

// egressDrops is the bytes the broadcaster's egress dropped (kbit).
func (r simResult) egressDrops() float64 {
	var d float64
	for i := range r.WireOffer {
		d += r.WireOffer[i] - r.WireSent[i]
	}
	return d
}

// ---------------------------------------------------------------- STREAM-LOAD-2-final, again

// dropShare is, over the seconds of a limit on the broadcaster's egress, the share of the offered
// wire bytes the egress dropped, and the share of the seconds it dropped any: the stand's
// udp_SndbufErrors (the qdisc's drops) over its sends, from rate_on to rate_off.
func (r simResult) dropShare(from, to float64) (bytes, secs float64) {
	var off, drop float64
	n, hit := 0, 0
	for s := int(from); s < len(r.WireOffer)-1 && float64(s+1) <= to; s++ {
		if r.CapKbps[s] <= 0 {
			continue
		}
		n++
		off += r.WireOffer[s]
		if d := r.WireOffer[s] - r.WireSent[s]; d > 1e-9 {
			drop += d
			hit++
		}
	}
	if n == 0 || off == 0 {
		return 0, 0
	}
	return drop / off, float64(hit) / float64(n)
}

// simRunAll plays scenarios on as many workers as there are CPUs.
func simRunAll(t *testing.T, scs []simScenario) []simResult {
	t.Helper()
	workers := min(runtime.NumCPU(), len(scs))
	rigs := make([]*simRig, workers)
	for i := range rigs {
		rigs[i] = newSimRig(t)
	}
	res := make([]simResult, len(scs))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				res[i] = runSim(rigs[w], scs[i])
			}
		}()
	}
	for i := range scs {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return res
}

// The LOAD-2-final cells with the ten seeds of STREAM-SIM-1b, three ways: as SIM-1b (no carrier),
// with the carrier as the stand wires it (the rate control's queue stays clean), and the
// counterfactual whose carrier drops reach the rate control. The stand (6919a9c5, three repeats):
// 1080p60 saw 18.5 / 0.7 / 0.7 %, no freeze over 1 s, tbf drops 6.1 / 4.4 / 4.9 % of the sends in
// 17 / 23 / 20 % of the seconds; 4K60 saw 2.1 / 0.7 / 0.7 %, freezes of 1082 and 1171 ms in two,
// tbf drops 3.2 / 4.7 / 1.5 % in 18 / 37 / 14 % of the seconds. A table, not a bar: nothing is
// fitted to it.
func TestStreamSim_Load2Carrier(t *testing.T) {
	if !*simLong {
		t.Skip("LOAD-2-final with the carrier: -streamsim")
	}
	type variant struct {
		name             string
		carrier, cfPress bool
	}
	variants := []variant{{"sim-1b", false, false}, {"carrier", true, false}, {"carrier+press(cf)", true, true}}
	// and the clean cells the stand carried without a freeze (60 and 144 fps, the preset): a carrier
	// that loses frames on them is too strict
	clean1080 := func(t testing.TB, seed int64) simScenario {
		return simScenario{Name: "clean 1080p60 1to3", Seed: seed, Seconds: 60, Fps: 60, PresetKbps: 12000, Viewers: 3,
			Trace: loadSimTrace(t, "1080p60-k2"), Wire: true}
	}
	clean2K := func(_ testing.TB, seed int64) simScenario {
		return simScenario{Name: "clean 2K144 1to3", Seed: seed, Seconds: 60, Fps: 144, PresetKbps: 38000, Viewers: 3,
			KeyRatio: 5.4, Wire: true}
	}
	cells := []func(testing.TB, int64) simScenario{simLoad2Cell1080, simLoad2Cell4K, clean1080, clean2K}
	var scs []simScenario
	for _, cell := range cells {
		for _, v := range variants {
			for seed := int64(1); seed <= 10; seed++ {
				sc := cell(t, seed)
				sc.Name = fmt.Sprintf("%s %s", sc.Name, v.name)
				sc.Carrier, sc.CarrierPressure = v.carrier, v.cfPress
				scs = append(scs, sc)
			}
		}
	}
	start := time.Now()
	res := simRunAll(t, scs)
	var b strings.Builder
	type span struct{ lo, hi float64 }
	widen := func(s *span, x float64) { s.lo, s.hi = min(s.lo, x), max(s.hi, x) }
	for g := 0; g < len(scs); g += 10 {
		saw, wsaw, fps, drop, dsec := span{1e9, -1e9}, span{1e9, -1e9}, span{1e9, -1e9}, span{1e9, -1e9}, span{1e9, -1e9}
		frz1, frzMax, cdrops := 0, 0, 0
		for i := g; i < g+10; i++ {
			r, sc := res[i], scs[i]
			db, ds := r.dropShare(sc.LimitedFromS, sc.ReleaseAtS)
			fmt.Fprintf(&b, "%-44s seed %2d | saw %5.1f %% wire %5.1f %% | frz %3d >1s %d max %5d ms | fps %4.0f | tbf drop %4.1f %% in %4.1f %% s | carrier drops %5d | queue drops %5d | rate fin %6.0f\n",
				sc.Name, sc.Seed, 100*r.OverCap, 100*r.OverCapWire, r.Freezes, r.Freezes1s, r.FreezeMaxMs, r.FpsMedian, 100*db, 100*ds, r.CarrierDropsOut, r.QueueDrops, r.FinalKbps)
			widen(&saw, 100*r.OverCap)
			widen(&wsaw, 100*r.OverCapWire)
			widen(&fps, r.FpsMedian)
			widen(&drop, 100*db)
			widen(&dsec, 100*ds)
			if r.Freezes1s > 0 {
				frz1++
			}
			frzMax = max(frzMax, r.FreezeMaxMs)
			cdrops += r.CarrierDropsOut
		}
		fmt.Fprintf(&b, "== %-41s | saw %.1f–%.1f %% wire %.1f–%.1f %% | freeze >1s in %d of 10, max %d ms | fps %.0f–%.0f | tbf drop %.1f–%.1f %% in %.0f–%.0f %% s | carrier drops %d\n",
			scs[g].Name, saw.lo, saw.hi, wsaw.lo, wsaw.hi, frz1, frzMax, fps.lo, fps.hi, drop.lo, drop.hi, dsec.lo, dsec.hi, cdrops)
	}
	t.Logf("\n%s", b.String())
	t.Logf("%d runs in %v", len(scs), time.Since(start).Round(time.Millisecond))
}
