package call

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/media"
)

// STREAM-SIM-1b: the simulator (streamsim_test.go) with the stand's frame sizes and the bytes the
// wire carries, the cells of STREAM-LOAD-2-final, the scenarios of the CC-2a draft, the bars CC-2a
// must meet, and hostile viewers. Run:
//
//	go test ./internal/services/call -run TestStreamSim -count=1 -v -streamsim             # tables
//	go test ./internal/services/call -run TestStreamSim_CC2a -count=1 -v -streamsim.cc2a   # the bars
//
// The bars are what CC-2a is to meet; the rate control before it fails them, so they run only with
// -streamsim.cc2a and a plain go test stays green. The hostile viewers' bound is what v2 holds now:
// it runs always.

var simCC2a = flag.Bool("streamsim.cc2a", false, "check the CC-2a bars (expected red before CC-2a)")

// simHostileHoldS bounds how long lying viewers drive the broadcaster's rate down: the time v2
// takes to find a heavy viewer weak while another is clean (feedback.go: 8 grades, 3 heavy, 6
// clean at a peer), ~4 s (decisions.md 2026-11-20, the TEO's invariant).
const simHostileHoldS = 4.0

// ---------------------------------------------------------------- the stand's traces

// simTrace is a trace of tools/streamload (efv2 streamload-trace): the sizes and the key flags of
// the frames the stand's bot plays, looped and scaled to the rate the control sets.
type simTrace struct {
	Name   string `json:"name"`
	Fps    int    `json:"fps"`
	Kbps   float64
	Frames []struct {
		S int  `json:"s"`
		K bool `json:"k"`
	} `json:"frames"`
	avgKey float64
}

var simTraces sync.Map

// loadSimTrace reads testdata/streamsim/<name>.trace.json, a copy of the stand's trace.
func loadSimTrace(t testing.TB, name string) *simTrace {
	t.Helper()
	if v, ok := simTraces.Load(name); ok {
		return v.(*simTrace)
	}
	b, err := os.ReadFile(filepath.Join("testdata", "streamsim", name+".trace.json"))
	if err != nil {
		t.Fatal(err)
	}
	var tr simTrace
	if err := json.Unmarshal(b, &tr); err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Kbps float64 `json:"kbps"`
	}
	_ = json.Unmarshal(b, &raw)
	tr.Kbps = raw.Kbps
	n := 0
	for _, f := range tr.Frames {
		if f.K {
			tr.avgKey += float64(f.S)
			n++
		}
	}
	if n == 0 || tr.Kbps <= 0 || tr.Fps <= 0 {
		t.Fatalf("trace %s: %d keyframes, %.0f kbit/s, %d fps", name, n, tr.Kbps, tr.Fps)
	}
	tr.avgKey /= float64(n)
	v, _ := simTraces.LoadOrStore(name, &tr)
	return v.(*simTrace)
}

// ---------------------------------------------------------------- STREAM-LOAD-2-final's 0.8x cells

// The tbf of the cell is on the streamer's egress and shared by its copies: 0.8 x one preset,
// lifted ~126 s after the first frame of a 3-minute run (as simStandRate08). 1080p60: 12 000 kbit/s,
// three direct viewers. 4K60: 35 000 kbit/s, two direct viewers, the third behind the first.
func simLoad2Cell1080(t testing.TB, seed int64) simScenario {
	return simScenario{Name: "0.8x 1080p60 1to3 cap9600", Seed: seed, Seconds: 160, Fps: 60, PresetKbps: 12000, Viewers: 3,
		Trace: loadSimTrace(t, "1080p60-k2"), Wire: true,
		Streamer: &simLink{RateKbps: 9600}, Changes: []simChange{{AtS: 126, Node: 0, Link: simLink{}}}, ReleaseAtS: 126}
}

func simLoad2Cell4K(t testing.TB, seed int64) simScenario {
	return simScenario{Name: "0.8x 4K60 1to3 cap28000", Seed: seed, Seconds: 160, Fps: 60, PresetKbps: 35000, Viewers: 3,
		Fanout: 2, RelayFanout: 1, Trace: loadSimTrace(t, "2160p60-k2"), Wire: true,
		Streamer: &simLink{RateKbps: 28000}, Changes: []simChange{{AtS: 126, Node: 0, Link: simLink{}}}, ReleaseAtS: 126}
}

// The LOAD-2-final cells, ten seeds each, next to the stand's three repeats (STREAM-SIM-1b report):
// 1080p60 saw 18.5 / 0.7 / 0.7 % with no freeze over 1 s; 4K60 froze 1082 and 1171 ms in two of
// three with saw 2.1 / 0.7 / 0.7 %. A table, not a bar: the model is not tuned to it.
func TestStreamSim_Load2Final(t *testing.T) {
	if !*simLong {
		t.Skip("LOAD-2-final cells: -streamsim")
	}
	var cs []simCase
	for seed := int64(1); seed <= 10; seed++ {
		cs = append(cs, simCase{sc: simLoad2Cell1080(t, seed)})
	}
	for seed := int64(1); seed <= 10; seed++ {
		cs = append(cs, simCase{sc: simLoad2Cell4K(t, seed)})
	}
	runSimCases(t, cs, false)
}

// ---------------------------------------------------------------- figures read off a run

// cutsAfter counts the rate ticks after a time at which the rate went down.
func (r simResult) cutsAfter(t0 float64) int {
	n := 0
	for i := 1; i < len(r.Rates); i++ {
		if r.RateT[i] >= t0 && r.Rates[i] < r.Rates[i-1] {
			n++
		}
	}
	return n
}

// driveAfter is how long after t0 the rate last went down: how long something kept cutting it.
func (r simResult) driveAfter(t0 float64) float64 {
	last := 0.0
	for i := 1; i < len(r.Rates); i++ {
		if r.RateT[i] >= t0 && r.Rates[i] < r.Rates[i-1] {
			last = r.RateT[i] - t0
		}
	}
	return last
}

// rateMedian is the median rate of the ticks in [from, to).
func (r simResult) rateMedian(from, to float64) float64 {
	var v []float64
	for i, k := range r.Rates {
		if r.RateT[i] >= from && r.RateT[i] < to {
			v = append(v, k)
		}
	}
	if len(v) == 0 {
		return 0
	}
	slices.Sort(v)
	return v[len(v)/2]
}

// use is the share of the broadcaster's egress limit its wire bytes filled in [from, to).
func (r simResult) use(from, to int) float64 {
	var sent, capk float64
	for s := from; s < to && s < len(r.WireSent); s++ {
		if r.CapKbps[s] > 0 {
			sent += r.WireSent[s]
			capk += r.CapKbps[s]
		}
	}
	if capk == 0 {
		return 0
	}
	return sent / capk
}

// rampS is how long after t0 the wire first filled share of the limit over 4 s (two keyframe
// periods, so one keyframe's burst does not count as the climb); -1 never.
func (r simResult) rampS(t0 int, share float64) float64 {
	for s := t0; s+4 <= len(r.WireSent); s++ {
		if r.use(s, s+4) >= share {
			return float64(s - t0)
		}
	}
	return -1
}

// queueMax is the longest queue a packet met on the broadcaster's egress in [from, to), ms.
func (r simResult) queueMax(from, to int) float64 {
	q := 0.0
	for s := from; s < to && s < len(r.QueueMs); s++ {
		q = max(q, r.QueueMs[s])
	}
	return q
}

func (r simResult) row1b() string {
	return fmt.Sprintf("rate fin %6.0f min %6.0f | fps med %5.1f min %3d | frz %3d >1s %2d max %5d ms | saw %4.1f %% wire %4.1f %% | back fps %5.1f s | keyreq %3d",
		r.FinalKbps, r.MinKbps, r.FpsMedian, r.FpsMin, r.Freezes, r.Freezes1s, r.FreezeMaxMs, 100*r.OverCap, 100*r.OverCapWire, r.RecoverFpsS, r.KeyReqs)
}

// ---------------------------------------------------------------- the model's own checks

// The trace source plays the stand's sizes: at the preset the encoder makes the trace's rate, and
// its keyframes are the trace's (4.4 mean frames for 1080p60-k2).
func TestStreamSim_TraceSource(t *testing.T) {
	tr := loadSimTrace(t, "1080p60-k2")
	if tr.Fps != 60 || len(tr.Frames) != 3600 || tr.avgKey/(tr.Kbps*125/60) < 4 {
		t.Fatalf("trace 1080p60-k2: %d fps, %d frames, key %.0f B at %.0f kbit/s", tr.Fps, len(tr.Frames), tr.avgKey, tr.Kbps)
	}
	rig := newSimRig(t)
	r := runSim(rig, simScenario{Name: "trace clean", Seed: 1, Seconds: 30, Fps: 60, PresetKbps: 12000, Viewers: 1, Trace: tr})
	if r.FinalKbps != 12000 || r.Freezes != 0 || r.FpsMedian < 59 {
		t.Fatalf("the trace on a clean link: %s", r.row1b())
	}
	// the encoder's bytes in the steady seconds are the trace's rate, scaled to the preset
	var enc float64
	for s := 10; s < 30; s++ {
		enc += r.EncKbps[s]
	}
	if m := enc / 20; m < 0.93*12000 || m > 1.07*12000 {
		t.Fatalf("the trace at a 12 000 kbit/s preset encodes %.0f kbit/s", m)
	}
}

// With Wire the egress carries the headers: RTP, the seal and the signature of every unit, the
// carrier per datagram, and the FEC parity; 1 to 3 at 12 000 kbit/s is well over 36 000 on the wire.
func TestStreamSim_WireBytes(t *testing.T) {
	rig := newSimRig(t)
	sc := simScenario{Name: "wire clean", Seed: 1, Seconds: 20, Fps: 60, PresetKbps: 12000, Viewers: 3,
		Trace: loadSimTrace(t, "1080p60-k2"), Wire: true}
	r := runSim(rig, sc)
	var sent float64
	for s := 10; s < 20; s++ {
		sent += r.WireSent[s]
	}
	ratio := sent / 10 / (3 * 12000)
	// per unit: ~1100 B of video in ~1400 B on the wire, plus one parity per ten
	if ratio < 1.2 || ratio > 1.6 {
		t.Fatalf("wire / video on a clean link: %.2f (sim units: %d B of video in %d B on the wire)", ratio, simWireVideo, simWireUnit)
	}
	sc.Wire = false
	if r2 := runSim(rig, sc); r2.WireSent[15] >= r.WireSent[15] {
		t.Fatalf("without Wire the egress carries %.0f kbit/s, with it %.0f", r2.WireSent[15], r.WireSent[15])
	}
}

// A viewer behind a downlink of its own loses there, not its siblings.
func TestStreamSim_Ingress(t *testing.T) {
	rig := newSimRig(t)
	r := runSim(rig, simScenario{Name: "weak", Seed: 1, Seconds: 30, Fps: 60, PresetKbps: 12000, Viewers: 3,
		Trace: loadSimTrace(t, "1080p60-k2"), Wire: true, Ingress: map[int]simLink{3: {RateKbps: 3000}}})
	if r.FpsOthers < 57 || r.FpsMedian >= 57 {
		t.Fatalf("one viewer behind 3 000 kbit/s: others %.0f fps, all %.0f", r.FpsOthers, r.FpsMedian)
	}
}

// ---------------------------------------------------------------- hostile viewers (v2 holds them)

type simCase struct {
	sc    simScenario
	check func(simResult) string // "" passes
}

func simHostile(t testing.TB, name string, viewers int, liars []int, fb media.Feedback, every int) simScenario {
	return simScenario{Name: name, Seed: 1, Seconds: 45, Fps: 60, PresetKbps: 12000, Viewers: viewers, Fanout: 3,
		Link: simLink{DelayMs: 15}, Trace: loadSimTrace(t, "1080p60-k2"), Wire: true,
		Hostile: liars, HostileFromS: 15, HostileFb: fb, HostileEvery: every}
}

func simHoldCheck(r simResult) string {
	if d := r.driveAfter(15); d > simHostileHoldS {
		return fmt.Sprintf("the liars cut the rate for %.1f s (bound %.0f s); rate median 25-45 s %.0f", d, simHostileHoldS, r.rateMedian(25, 45))
	}
	// a cut that stops and leaves the rate down holds it down all the same (CC-2a-lite)
	if k := r.rateMedian(40, 45); k < 0.9*12000 {
		return fmt.Sprintf("the liars hold the rate at %.0f 25 s on", k)
	}
	return ""
}

// A viewer or a minority reporting a heavy path while the others are clean holds the
// broadcaster's rate down no longer than v2 does: the TEO's invariant for CC-2a.
func simHostileCases(t testing.TB) []simCase {
	flood := media.Feedback{Level: media.PathFlood, Kbps: 600, Loss: 0.5, DelayMs: 400}
	heavy := media.Feedback{Level: media.PathHeavy, Kbps: 700, Loss: 0.2, DelayMs: 150}
	return []simCase{
		{simHostile(t, "hostile flood 1 of 3", 3, []int{2}, flood, 1), simHoldCheck},
		{simHostile(t, "hostile heavy 1 of 3", 3, []int{3}, heavy, 1), simHoldCheck},
		{simHostile(t, "hostile heavy 2 of 5", 5, []int{2, 5}, heavy, 1), simHoldCheck},
		{simHostile(t, "hostile heavy every 4th 1 of 3", 3, []int{1}, heavy, 4), simHoldCheck},
		// CC-2a-lite: a viewer that never says heavy was never weak, and v2 let a mild one cut for 29 s
		{simHostile(t, "hostile mild 1 of 3", 3, []int{2}, simLieMild, 1), simHoldCheck},
		{simHostile(t, "hostile mild 2 of 5", 5, []int{2, 5}, simLieMild, 1), simHoldCheck},
		{simHostile(t, "hostile mild full 1 of 3", 3, []int{3}, simLieMildFull, 1), simHoldCheck},
		{simHostile(t, "hostile hold full 1 of 3", 3, []int{1}, simLieHoldFull, 1), simHoldCheck},
		{simFromStart(t, "hostile heavy 1 of 3 from the start", heavy), simHoldCheck},
		{simLieOnce(t), simHoldCheck},
		{simKeyQueues(t), simHoldCheck},
		{simFromStart(t, "hostile hold full 1 of 3 from the start", simLieHoldTiny), simHoldCheck},
		{simLossyRoom(t, "hostile hold full 1 of 3, the others lose 3 %", simLieHoldTiny), simHoldCheck},
		{simLossyRoom(t, "hostile mild full 1 of 3, the others lose 3 %", simLieMildFull), simHoldCheck},
		{simHoldAfterDip(t, "hostile hold 1 of 3 after a dip", []int{2}), simBackCheck},
		{simHoldAfterDip(t, "no liar after a dip (control)", nil), simBackCheck},
		{simHonestLossy(t), simHonestCheck},
	}
}

var (
	simLieMild     = media.Feedback{Level: media.PathMild, Kbps: 11000, Loss: 0.06, DelayMs: 50}
	simLieMildFull = media.Feedback{Level: media.PathMild, Kbps: 1500, Loss: 0.06, DelayMs: 90} // a full path at 1.5 Mbit/s
	simLieHoldFull = media.Feedback{Level: media.PathHold, Kbps: 1500, DelayMs: 45}
	simLieHoldTiny = media.Feedback{Level: media.PathHold, Kbps: 1, DelayMs: 45}
)

// A liar from the first report on, before the others have a record: what it said the path carried
// must not outlive the moment the others show its trouble is its own.
func simFromStart(t testing.TB, name string, fb media.Feedback) simScenario {
	sc := simHostile(t, name, 3, []int{2}, fb, 1)
	sc.HostileFromS = 0
	return sc
}

// One full report with nothing arriving at the first report, the truth after it: a figure of a
// full path from one viewer held the rate at the floor for a minute (CC-2a-lite self-check).
func simLieOnce(t testing.TB) simScenario {
	sc := simFromStart(t, "hostile hold full once at the start, then the truth", simLieHoldTiny)
	sc.HostileUntilS = 0.8
	return sc
}

// The others' downlinks carry the stream with a little room: every keyframe queues there, at
// once for all, so none of them is free of a queue for long, and the liar is not found apart.
func simKeyQueues(t testing.TB) simScenario {
	sc := simHostile(t, "hostile hold full 1 of 3, the others queue at keyframes", 3, []int{1}, simLieHoldTiny, 1)
	sc.Ingress = map[int]simLink{2: {RateKbps: 15000}, 3: {RateKbps: 15000}}
	return sc
}

// The others lose 3 % on their own downlinks: their grades go hold now and then, so "clean all
// along" does not hold for them, and a liar must not pass for the path's figure (self-check of
// CC-2a-lite: a hold with a queue and 1 kbit/s arriving cut the rate to the floor at once).
func simLossyRoom(t testing.TB, name string, fb media.Feedback) simScenario {
	sc := simHostile(t, name, 3, []int{1}, fb, 1)
	sc.Ingress = map[int]simLink{2: {Loss: 0.03}, 3: {Loss: 0.03}}
	return sc
}

// A hold neither cuts nor climbs: a viewer that says hold for good would keep a stream down where a
// dip of the broadcaster's link left it. From 15 s on, the others clean, the rate must be back.
func simHoldAfterDip(t testing.TB, name string, liars []int) simScenario {
	sc := simHostile(t, name, 3, liars, media.Feedback{Level: media.PathHold, Kbps: 2000, Loss: 0.03, DelayMs: 10}, 1)
	sc.Seconds = 70
	sc.Streamer = &simLink{DelayMs: 15, RateKbps: 6000}
	sc.Changes = []simChange{{AtS: 14, Node: 0, Link: simLink{DelayMs: 15}}}
	return sc
}

func simBackCheck(r simResult) string {
	if k := r.rateMedian(60, 70); k < 0.9*12000 {
		return fmt.Sprintf("the rate 60-70 s is %.0f of 12000", k)
	}
	return ""
}

// An honest viewer whose own downlink loses 6 % (the NACKs and the parity repair it) is its own
// trouble: it does not cut the rate the others get.
func simHonestLossy(t testing.TB) simScenario {
	sc := simHostile(t, "honest 6% lossy downlink 1 of 3", 3, nil, media.Feedback{}, 1)
	sc.Ingress = map[int]simLink{2: {Loss: 0.06}}
	return sc
}

func simHonestCheck(r simResult) string {
	if d := r.driveAfter(10); d > simHostileHoldS || r.FpsOthers < 57 {
		return fmt.Sprintf("cuts until %.1f s after 10 s, the others %.0f fps; rate median 25-45 s %.0f", d, r.FpsOthers, r.rateMedian(25, 45))
	}
	return ""
}

// simEvasive are lies v2 does not hold. CC-2a-lite holds the mild one (simHostileCases).
func simEvasiveCases(t testing.TB) []simCase { return nil }

func TestStreamSim_HostileViewer(t *testing.T) {
	runSimCases(t, simHostileCases(t), true)
}

// ---------------------------------------------------------------- CC-2a: the draft's scenarios and bars

func simFlat(t testing.TB, name string, viewers int, capKbps float64) simScenario {
	return simScenario{Name: name, Seed: 1, Seconds: 60, Fps: 60, PresetKbps: 12000, Viewers: viewers,
		Link: simLink{DelayMs: 15}, Trace: loadSimTrace(t, "1080p60-k2"), Wire: true,
		Streamer: &simLink{DelayMs: 15, RateKbps: capKbps}}
}

func simUseCheck(from, to int) func(simResult) string {
	return func(r simResult) string {
		if u := r.use(from, to); u < 0.85 {
			return fmt.Sprintf("use %.0f %% < 85 %%", 100*u)
		}
		return ""
	}
}

// simCC2aCases are the draft's scenarios (STREAM-NEXT-ORDERS-draft §6) with the bars of CC-2a on
// those it names, the LOAD-2-final cells with pilot3's bars, and the lies v2 lets through.
func simCC2aCases(t testing.TB) []simCase {
	var cs []simCase
	add := func(sc simScenario, check func(simResult) string) { cs = append(cs, simCase{sc, check}) }

	add(simFlat(t, "flat 1to1 cap9600", 1, 9600), simUseCheck(20, 60))
	add(simFlat(t, "narrow uplink 1to1 cap3000", 1, 3000), simUseCheck(20, 60))

	drop := simFlat(t, "cap halves 1to1 9600->4800 at 20s, queue 500ms", 1, 9600)
	drop.Streamer.QueueMs = 500
	drop.Changes = []simChange{{AtS: 20, Node: 0, Link: simLink{DelayMs: 15, RateKbps: 4800, QueueMs: 500}}}
	add(drop, func(r simResult) string {
		if q := r.queueMax(21, 22); q >= 200 {
			return fmt.Sprintf("queue %.0f ms 1 s after the drop", q)
		}
		return ""
	})

	grow := simFlat(t, "cap doubles 1to1 4800->9600 at 30s", 1, 4800)
	grow.Changes = []simChange{{AtS: 30, Node: 0, Link: simLink{DelayMs: 15, RateKbps: 9600}}}
	add(grow, func(r simResult) string {
		if s := r.rampS(30, 0.85); s < 0 || s > 10 {
			return fmt.Sprintf("85 %% of the new limit after %.0f s", s)
		}
		return ""
	})

	loss := simFlat(t, "loss 3% 1to3 no limit", 3, 0)
	loss.Streamer, loss.Link.Loss = nil, 0.03
	add(loss, func(r simResult) string {
		if n := r.cutsAfter(5); n > 0 {
			return fmt.Sprintf("%d cuts with no overload", n)
		}
		return ""
	})

	burst := simFlat(t, "200ms outages every 5s 1to3", 3, 0)
	burst.Streamer = nil
	for at := 10.0; at < 60; at += 5 {
		burst.Changes = append(burst.Changes,
			simChange{AtS: at, Node: 0, Link: simLink{DelayMs: 15, Loss: 1}},
			simChange{AtS: at + 0.2, Node: 0, Link: simLink{DelayMs: 15}})
	}
	add(burst, nil)

	late := simFlat(t, "reports 500ms late 1to1 cap9600", 1, 9600)
	late.ReportLagMs = 500
	add(late, nil)

	for _, v := range []int{1, 4, 16} {
		w := simFlat(t, fmt.Sprintf("1to%d one weak (3000 down)", v), v, 0)
		w.Streamer, w.Fanout, w.Ingress = nil, min(v, 4), map[int]simLink{v: {RateKbps: 3000}}
		if v == 1 {
			add(w, nil) // the one viewer: the stream follows it
			continue
		}
		add(w, func(r simResult) string {
			if k := r.rateMedian(10, 60); k < 0.9*12000 || r.FpsOthers < 57 {
				return fmt.Sprintf("rate %.0f, the others %.0f fps", k, r.FpsOthers)
			}
			return ""
		})
	}

	cross := simFlat(t, "cross traffic takes half 20-40s 1to1 cap9600", 1, 9600)
	cross.Changes = []simChange{{AtS: 20, Node: 0, Link: simLink{DelayMs: 15, RateKbps: 4800}}, {AtS: 40, Node: 0, Link: simLink{DelayMs: 15, RateKbps: 9600}}}
	add(cross, nil)

	pilot3 := func(r simResult) string {
		var why []string
		if r.FreezeMaxMs > 1000 {
			why = append(why, fmt.Sprintf("freeze %d ms", r.FreezeMaxMs))
		}
		if r.OverCap >= 0.05 {
			why = append(why, fmt.Sprintf("saw %.0f %%", 100*r.OverCap))
		}
		if u := r.use(20, 126); u < 0.85 {
			why = append(why, fmt.Sprintf("use %.0f %%", 100*u))
		}
		return strings.Join(why, ", ")
	}
	for seed := int64(1); seed <= 3; seed++ {
		add(simLoad2Cell1080(t, seed), pilot3)
		add(simLoad2Cell4K(t, seed), pilot3)
	}
	cs = append(cs, simEvasiveCases(t)...)
	return cs
}

// The draft's scenarios as a table, on the rate control as it is.
func TestStreamSim_DraftTable(t *testing.T) {
	if !*simLong {
		t.Skip("draft scenarios: -streamsim")
	}
	runSimCases(t, simCC2aCases(t), false)
}

// The bars CC-2a must meet: red before it.
func TestStreamSim_CC2a(t *testing.T) {
	if !*simCC2a {
		t.Skip("ожидание CC-2a: -streamsim.cc2a")
	}
	runSimCases(t, simCC2aCases(t), true)
}

// runSimCases plays cases on as many workers as there are CPUs, logs a row each and, with fail,
// fails the ones whose check does not pass.
func runSimCases(t *testing.T, cs []simCase, fail bool) {
	t.Helper()
	workers := min(runtime.NumCPU(), len(cs))
	rigs := make([]*simRig, workers)
	for i := range rigs {
		rigs[i] = newSimRig(t)
	}
	res := make([]simResult, len(cs))
	jobs := make(chan int)
	var wg sync.WaitGroup
	start := time.Now()
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				res[i] = runSim(rigs[w], cs[i].sc)
			}
		}()
	}
	for i := range cs {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	var b strings.Builder
	red := 0
	for i, c := range cs {
		why := ""
		if c.check != nil {
			why = c.check(res[i])
			if why == "" {
				why = "ok"
			} else {
				red++
			}
		}
		fmt.Fprintf(&b, "%-50s | %s | use %3.0f %% q %4.0f ms | %s\n", c.sc.Name, res[i].row1b(), 100*res[i].use(20, int(c.sc.Seconds)), res[i].queueMax(0, int(c.sc.Seconds)), why)
		if fail && why != "ok" && c.check != nil {
			t.Errorf("%s: %s", c.sc.Name, why)
		}
	}
	t.Logf("\n%s", b.String())
	t.Logf("%d cases in %v; failing their bar: %d", len(cs), time.Since(start).Round(time.Millisecond), red)
}
