package call

import (
	"flag"
	"fmt"
	"math/rand"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// Scenarios of the stream rate simulator (streamsim_test.go). Run:
//
//	go test ./internal/services/call -run TestStreamSim -count=1 -v -streamsim
//
// Without -streamsim only the model's own checks run (under a second); the stand cells (~3 s) and
// the sweep (~6 s on 12 CPUs) need it. -streamsim.seconds sets the length of the sweep's runs; the
// stand cells keep the stand's length.

var (
	simLong         = flag.Bool("streamsim", false, "run the simulator's stand cells and sweep")
	simSweepSeconds = flag.Float64("streamsim.seconds", 60, "length of each sweep run, in virtual seconds")
)

// The stand's cells (tools/streamload/slrun.py): every node's egress carries the profile; rate0.8
// is a tbf on the streamer's egress at 0.8 x the preset (burst 48 KB, latency 60 ms), lifted 20 s +
// 70 % of the run after the start, which is ~126 s after the first frame of a 3-minute run.
func simStandLoss2(seed int64) simScenario {
	return simScenario{Name: "loss2 1080p60 1to3", Seed: seed, Seconds: 160, Fps: 60, PresetKbps: 12000, Viewers: 3,
		Link: simLink{DelayMs: 15, Loss: 0.02}}
}

func simStandRate08(seed int64) simScenario {
	return simScenario{Name: "rate0.8 1080p60 1to3", Seed: seed, Seconds: 160, Fps: 60, PresetKbps: 12000, Viewers: 3,
		Streamer: &simLink{RateKbps: 0.8 * 12000}, Changes: []simChange{{AtS: 126, Node: 0, Link: simLink{}}},
		ReleaseAtS: 126}
}

func simStand2K144x8(seed int64) simScenario {
	return simScenario{Name: "2K144 1to8 clean", Seed: seed, Seconds: 160, Fps: 144, PresetKbps: 38000, Viewers: 8,
		Fanout: 4, RelayFanout: 2, KeyRatio: 5.4}
}

func (r simResult) row() string {
	return fmt.Sprintf("final %6.0f min %6.0f | fps med %5.1f min %3d | freezes %3d max %5d ms | over-cap %4.1f %% | back fps %5.1f s rate %5.1f s | resends %6d keyreq %3d cuts %2d",
		r.FinalKbps, r.MinKbps, r.FpsMedian, r.FpsMin, r.Freezes, r.FreezeMaxMs, 100*r.OverCap, r.RecoverFpsS, r.RecoverRateS, r.Resends, r.KeyReqs, r.LayerCuts)
}

func TestStreamSim_SameSeedSameRun(t *testing.T) {
	rig := newSimRig(t)
	sc := simStandLoss2(3)
	sc.Seconds = 30
	a, b := runSim(rig, sc), runSim(rig, sc)
	if fmt.Sprint(a) != fmt.Sprint(b) {
		t.Fatalf("one seed, two runs:\n%s\n%s", a.row(), b.row())
	}
	sc.Seed = 4
	if c := runSim(rig, sc); fmt.Sprint(c) == fmt.Sprint(a) {
		t.Fatal("another seed gave the very same run: the loss does not follow the seed")
	}
}

// The model's own checks: a clean link carries the preset to every viewer at the full frame rate.
func TestStreamSim_CleanLinkCarriesThePreset(t *testing.T) {
	rig := newSimRig(t)
	for _, v := range []int{1, 3, 8} {
		r := runSim(rig, simScenario{Name: "clean", Seed: 1, Seconds: 30, Fps: 60, PresetKbps: 12000, Viewers: v, Fanout: 3})
		if r.FinalKbps != 12000 || r.MinKbps != 12000 || r.Freezes != 0 || r.FpsMedian < 59 || r.Resends != 0 {
			t.Fatalf("1 to %d on a clean link: %s", v, r.row())
		}
	}
}

// A shaper of half the stream holds packets up to its queue and drops past it; a policer of half
// drops at once; Gilbert-Elliott loses what its states say.
func TestStreamSim_Egress(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	newEg := func(l simLink) *simEgress {
		return &simEgress{cfg: l}
	}
	// 1000 kbit/s = 125 bytes/ms; 1250-byte packets every 5 ms is twice that
	sh := newEg(simLink{RateKbps: 1000, BurstB: 1, QueueMs: 60, DelayMs: 10})
	po := newEg(simLink{RateKbps: 1000, BurstB: 2500, Police: true})
	var shPassed, poPassed int
	var lastDelay int64
	for i := 0; i < 2000; i++ {
		now := int64(i) * 5000
		if at, ok := sh.send(rng, now, 1250, true); ok {
			shPassed++
			lastDelay = at - now
		}
		if _, ok := po.send(rng, now, 1250, true); ok {
			poPassed++
		}
	}
	if shPassed < 950 || shPassed > 1050 || poPassed < 950 || poPassed > 1050 {
		t.Fatalf("half of a twice-too-fast stream passes: shaper %d, policer %d of 2000", shPassed, poPassed)
	}
	if lastDelay < 60_000 || lastDelay > 81_000 {
		t.Fatalf("a full shaper queue of 60 ms plus 10 ms of delay: %d µs", lastDelay)
	}
	ge := newEg(simLink{GE: &simGE{P: 0.01, R: 0.25, LossBad: 0.7, LossGood: 0.001}})
	lost := 0
	for i := 0; i < 200000; i++ {
		if _, ok := ge.send(rng, int64(i), 100, false); !ok {
			lost++
		}
	}
	// stationary: bad 0.01/(0.01+0.25) = 3.8 %, loss 0.7 x 3.8 % + 0.1 % ≈ 2.8 %
	if p := float64(lost) / 200000; p < 0.022 || p > 0.034 {
		t.Fatalf("netem gemodel 1%% 25%% 70%% 0.1%% loses %.3f", p)
	}
}

// The stand's three cells, three seeds each, as the stand's three repeats: the figures go to the
// report (STREAM-SIM-1) next to the stand's. Nothing here is a bar: the table is the result.
func TestStreamSim_StandCells(t *testing.T) {
	if !*simLong {
		t.Skip("stand cells: -streamsim")
	}
	cells := []func(int64) simScenario{simStandLoss2, simStandRate08, simStand2K144x8}
	type out struct {
		name string
		rows []simResult
	}
	res := make([]out, len(cells))
	var wg sync.WaitGroup
	start := time.Now()
	for i, mk := range cells {
		res[i].rows = make([]simResult, 3)
		for s := range 3 {
			wg.Add(1)
			rig := newSimRig(t)
			go func() {
				defer wg.Done()
				sc := mk(int64(s + 1))
				res[i].name = sc.Name
				res[i].rows[s] = runSim(rig, sc)
			}()
		}
	}
	wg.Wait()
	for _, o := range res {
		for s, r := range o.rows {
			t.Logf("%-22s seed %d | %s", o.name, s+1, r.row())
		}
	}
	t.Logf("9 runs of 160 virtual s in %v", time.Since(start).Round(time.Millisecond))
}

// The sweep: hundreds of scenarios of a 1080p60 stream (loss, Gilbert-Elliott, a shaper or a
// policer at a share of the preset lifted at 2/3 of the run, late reports, 1 to 1/3/8) on as many
// workers as there are CPUs. It shows the speed and where the control is red by the stand's bars.
func TestStreamSim_Sweep(t *testing.T) {
	if !*simLong {
		t.Skip("sweep: -streamsim")
	}
	secs := *simSweepSeconds
	scs := simSweepScenarios(secs)
	workers := runtime.NumCPU()
	rigs := make([]*simRig, workers)
	for i := range rigs {
		rigs[i] = newSimRig(t)
	}
	res := make([]simResult, len(scs))
	jobs := make(chan int)
	var wg sync.WaitGroup
	start := time.Now()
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
	took := time.Since(start)
	red := 0
	var b strings.Builder
	for i, sc := range scs {
		r := res[i]
		why := simJudge(sc, r)
		if why != "" {
			red++
		}
		fmt.Fprintf(&b, "%-40s | %s | %s\n", sc.Name, r.row(), why)
	}
	t.Logf("\n%s", b.String())
	t.Logf("%d scenarios of %.0f virtual s on %d workers in %v; red by the stand's bars: %d", len(scs), secs, workers, took.Round(time.Millisecond), red)
}

// simSweepScenarios are the cells of the sweep, runs of secs virtual seconds; a cell's seed is its place in the list.
func simSweepScenarios(secs float64) []simScenario {
	var scs []simScenario
	for _, v := range []int{1, 3, 8} {
		for _, loss := range []float64{0, 0.005, 0.01, 0.02, 0.03, 0.05} {
			for _, lim := range []float64{0, 0.5, 0.8, 1.2} {
				for _, police := range []bool{false, true} {
					if lim == 0 && police {
						continue
					}
					for _, lag := range []float64{0, 300} {
						sc := simScenario{Seed: int64(len(scs) + 1), Seconds: secs, Fps: 60, PresetKbps: 12000, Viewers: v, Fanout: 3,
							Link: simLink{DelayMs: 15, Loss: loss}, ReportLagMs: lag}
						if lim > 0 {
							st := sc.Link
							st.RateKbps, st.Police = lim*12000*float64(min(v, 3)), police
							sc.Streamer = &st
							sc.Changes = []simChange{{AtS: secs * 2 / 3, Node: 0, Link: sc.Link}}
							sc.ReleaseAtS = secs * 2 / 3
						}
						sc.Name = fmt.Sprintf("1to%d loss%.1f lim%.1f police=%v lag%.0f", v, 100*loss, lim, police, lag)
						scs = append(scs, sc)
					}
				}
			}
		}
	}
	for _, v := range []int{3, 8} {
		sc := simScenario{Seed: int64(len(scs) + 1), Seconds: secs, Fps: 60, PresetKbps: 12000, Viewers: v, Fanout: 3,
			Link: simLink{DelayMs: 15, GE: &simGE{P: 0.01, R: 0.25, LossBad: 0.7, LossGood: 0.001}}}
		sc.Name = fmt.Sprintf("1to%d burst(GE)", v)
		scs = append(scs, sc)
	}
	return scs
}

// simJudge is the stand's judge in short: what would turn a cell red.
func simJudge(sc simScenario, r simResult) string {
	var why []string
	fps := float64(sc.Fps)
	limited := sc.Streamer != nil && sc.Streamer.RateKbps > 0
	switch {
	case limited && sc.Streamer.RateKbps < float64(sc.PresetKbps)*float64(min(sc.Viewers, sc.Fanout)):
		if r.FreezeMaxMs > 1000 {
			why = append(why, fmt.Sprintf("freeze %d ms", r.FreezeMaxMs))
		}
		if r.OverCap > 0.05 {
			why = append(why, fmt.Sprintf("saw %.0f %%", 100*r.OverCap))
		}
		if r.RecoverFpsS < 0 || r.RecoverFpsS > 5 {
			why = append(why, fmt.Sprintf("fps back in %.0f s", r.RecoverFpsS))
		}
	case sc.Link.Loss <= 0.02 && sc.Link.GE == nil:
		if r.FpsMedian < 0.95*fps {
			why = append(why, fmt.Sprintf("fps %.0f", r.FpsMedian))
		}
		if per := float64(r.Freezes) / max(sc.Seconds/60, 0.1) / float64(sc.Viewers); per > 1 {
			why = append(why, fmt.Sprintf("%.1f freezes/min", per))
		}
	}
	return strings.Join(why, ", ")
}

// simStandQueueFree: the streamer's egress is narrow with a deep queue for 3 s, then free again.
func simStandQueueFree(seed int64) simScenario {
	free := simLink{RateKbps: 100000}
	return simScenario{Name: "queue 3 s then free 1080p60 1to3", Seed: seed, Seconds: 120, Fps: 60, PresetKbps: 12000, Viewers: 3,
		Streamer: &free, ReleaseAtS: 33,
		Changes: []simChange{{AtS: 30, Node: 0, Link: simLink{RateKbps: 3000, QueueMs: 3000}}, {AtS: 33, Node: 0, Link: free}}}
}
