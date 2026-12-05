package call

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math/rand"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/media"
)

// The simulator's viewer meter (simMeter, streamsim_test.go) is a copy of media's rxMeter, which the
// call package cannot reach. This test plays the script media's TestStreamSimMeterGolden plays
// through the real meter and wants the same windows, from the same golden file.

type simMeterOp struct {
	Op   string `json:"op"`
	Seq  uint32 `json:"seq,omitempty"`
	Ts   uint32 `json:"ts,omitempty"`
	Size int    `json:"size,omitempty"`
	Now  int64  `json:"now,omitempty"`
	N    int    `json:"n,omitempty"`
	Ms   int64  `json:"ms,omitempty"`
}

// simMeterScript is media's streamsimScript, line for line; the golden file's hash checks it.
func simMeterScript() []simMeterOp {
	rng := rand.New(rand.NewSource(7))
	var ops []simMeterOp
	var seq uint32 = 1000
	now := int64(5_000_000)
	ts := uint32(4_999_000)
	queue := int64(0)
	for w := 0; w < 160; w++ {
		perWin := []int{20, 80, 400, 1200}[w/40]
		lossP := []float64{0, 0.02, 0.05, 0.12, 0.3}[w%5]
		if w%20 < 4 {
			queue += 30
		} else if queue > 0 {
			queue -= 20
		}
		if w == 97 {
			seq += 9000
		}
		var resend []simMeterOp
		for i := 0; i < perWin; i++ {
			seq++
			step := int64(250 / perWin)
			now += max(step, 1)
			ts += uint32(max(step, 1))
			if rng.Float64() < lossP {
				ops = append(ops, simMeterOp{Op: "lost", N: 1})
				resend = append(resend, simMeterOp{Op: "add", Seq: seq, Ts: ts, Size: 1100, Now: now + 60})
				continue
			}
			ops = append(ops, simMeterOp{Op: "add", Seq: seq, Ts: ts, Size: 900 + rng.Intn(300), Now: now + 15 + queue + int64(rng.Intn(4))})
		}
		ops = append(ops, resend...)
		if w%7 == 3 {
			continue
		}
		ops = append(ops, simMeterOp{Op: "win", Ms: []int64{250, 300, 500}[w%3]})
	}
	return ops
}

func TestStreamSim_MeterMatchesMedia(t *testing.T) {
	b, err := os.ReadFile("media/testdata/streamsim_meter.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Script string           `json:"script_sha256"`
		Want   []media.Feedback `json:"want"`
	}
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	script := simMeterScript()
	raw, _ := json.Marshal(script)
	h := sha256.Sum256(raw)
	if hex.EncodeToString(h[:]) != g.Script {
		t.Fatal("simMeterScript is no longer media's streamsimScript")
	}
	m := newSimMeter()
	var got []media.Feedback
	for _, op := range script {
		switch op.Op {
		case "add":
			m.add(op.Seq, op.Ts, op.Size, op.Now)
		case "lost":
			m.lost += float64(op.N)
		case "win":
			got = append(got, m.window(time.Duration(op.Ms)*time.Millisecond))
		}
	}
	if !reflect.DeepEqual(got, g.Want) {
		for i := range got {
			if i < len(g.Want) && got[i] != g.Want[i] {
				t.Fatalf("window %d: the copy gives %+v, media's rxMeter %+v: make simMeter follow media/feedback.go", i, got[i], g.Want[i])
			}
		}
		t.Fatalf("the copy gives %d windows, media's rxMeter %d", len(got), len(g.Want))
	}
}

// simMeter is media's rxMeter (media/feedback.go), copied: the call package cannot reach it. The grade
// is the real one (media.CongestionOf). Keep it line for line with rxMeter; TestStreamSim_MeterMatchesMedia
// says when it is not.
const (
	simFbBaseline = 40
	simFbMinUnits = 30
	simFbLateMs   = 25
	simFbJump     = 4096
)

type simMeter struct {
	started   bool
	highest   uint32
	newestTs  uint32
	units     float64
	lost      float64
	prevUnits float64
	prevLost  float64
	bytes     int
	delaySum  int64
	delayN    int
	delayMin  int64
	baselines [simFbBaseline]int64
	nBase     int
	prevQ     int
}

func newSimMeter() *simMeter { return &simMeter{} }

func (r *simMeter) add(seq uint32, ts uint32, size int, now int64) {
	if jump := int32(seq - r.highest); !r.started || jump > simFbJump || jump < -simFbJump {
		r.started, r.highest, r.newestTs = true, seq, ts
		r.units, r.lost, r.prevUnits, r.prevLost = 0, 0, 0, 0
	}
	if jump := int32(seq - r.highest); jump > 0 {
		r.units += float64(jump)
		r.highest = seq
	}
	if int32(ts-r.newestTs) > 0 {
		r.newestTs = ts
	}
	if int32(r.newestTs-ts) > simFbLateMs {
		return
	}
	r.bytes += size
	d := int64(int32(uint32(now) - ts))
	if r.delayN == 0 || d < r.delayMin {
		r.delayMin = d
	}
	r.delaySum += d
	r.delayN++
}

func (r *simMeter) window(interval time.Duration) media.Feedback {
	var fb media.Feedback
	if !r.started {
		return fb
	}
	fb.Kbps = int(int64(r.bytes) * 8 / max(interval.Milliseconds(), 1))
	units, lost := r.units+r.prevUnits, r.lost+r.prevLost
	lossKnown := units >= simFbMinUnits
	burst := 0.0
	if units > 0 {
		fb.Loss = min(1, lost/units)
		fb.FirstLoss = fb.Loss // the simulator rebuilds nothing from parity
	}
	if r.units >= simFbMinUnits {
		burst = min(1, r.lost/r.units)
	}
	if r.delayN > 0 {
		r.baselines[r.nBase%simFbBaseline] = r.delayMin
		r.nBase++
		base := r.baselines[0]
		for i := 1; i < min(r.nBase, simFbBaseline); i++ {
			base = min(base, r.baselines[i])
		}
		fb.DelayMs = int(max(0, r.delaySum/int64(r.delayN)-base))
	}
	fb.Level = media.CongestionOf(fb.Loss, burst, units, lossKnown, fb.DelayMs, r.prevQ)
	r.prevQ = fb.DelayMs
	if r.units >= simFbMinUnits/2 {
		r.prevUnits, r.prevLost = r.units, r.lost
		r.units, r.lost = 0, 0
	}
	r.bytes, r.delaySum, r.delayN = 0, 0, 0
	return fb
}
