package media

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// The stream simulator (call/streamsim_*_test.go) cannot reach rxMeter from the call package, so it
// runs a copy of it. This test keeps the copy honest: it plays a fixed script of arrivals, losses and
// windows through the real meter and checks the result against a golden file; the call package
// plays the same script through its copy against the same file. A change to rxMeter turns this
// test red until the golden file is written again (-streamsim.update), and then the copy's test is
// red until the copy follows.

var streamsimUpdate = flag.Bool("streamsim.update", false, "rewrite testdata/streamsim_meter.golden.json from the real rxMeter")

// streamsimMeterOp is one step of the script: "add" a fragment, "lost" units, or close a "win"dow.
type streamsimMeterOp struct {
	Op   string `json:"op"`
	Seq  uint32 `json:"seq,omitempty"`
	Ts   uint32 `json:"ts,omitempty"`
	Size int    `json:"size,omitempty"`
	Now  int64  `json:"now,omitempty"`
	N    int    `json:"n,omitempty"`
	Ms   int64  `json:"ms,omitempty"`
}

// The golden file keeps the script's hash, not the script: the call package builds the same script
// with its own copy of streamsimScript, and the hash says the two agree.
type streamsimMeterGolden struct {
	Script string     `json:"script_sha256"`
	Want   []Feedback `json:"want"`
}

func streamsimHash(script []streamsimMeterOp) string {
	b, _ := json.Marshal(script)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

const streamsimGoldenPath = "testdata/streamsim_meter.golden.json"

// streamsimScript is a mix of what a viewer sees: steady arrivals at a few rates, random loss,
// resends a NACK later, a queue that builds and drains, a jump of the stream, quiet windows.
func streamsimScript() []streamsimMeterOp {
	rng := rand.New(rand.NewSource(7))
	var ops []streamsimMeterOp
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
			seq += 9000 // the stream restarted
		}
		var resend []streamsimMeterOp
		for i := 0; i < perWin; i++ {
			seq++
			step := int64(250 / perWin)
			now += max(step, 1)
			ts += uint32(max(step, 1))
			if rng.Float64() < lossP {
				ops = append(ops, streamsimMeterOp{Op: "lost", N: 1})
				resend = append(resend, streamsimMeterOp{Op: "add", Seq: seq, Ts: ts, Size: 1100, Now: now + 60})
				continue
			}
			ops = append(ops, streamsimMeterOp{Op: "add", Seq: seq, Ts: ts, Size: 900 + rng.Intn(300), Now: now + 15 + queue + int64(rng.Intn(4))})
		}
		ops = append(ops, resend...)
		if w%7 == 3 {
			continue // two windows' worth of arrivals before the next close
		}
		ops = append(ops, streamsimMeterOp{Op: "win", Ms: []int64{250, 300, 500}[w%3]})
	}
	return ops
}

// streamsimRun plays a script through the real meter.
func streamsimRun(script []streamsimMeterOp) []Feedback {
	r := newRxMeter()
	var out []Feedback
	for _, op := range script {
		switch op.Op {
		case "add":
			r.add(op.Seq, op.Ts, op.Size, op.Now)
		case "lost":
			r.lost += float64(op.N)
		case "win":
			out = append(out, r.window(time.Duration(op.Ms)*time.Millisecond))
		}
	}
	return out
}

func TestStreamSimMeterGolden(t *testing.T) {
	script := streamsimScript()
	got := streamsimRun(script)
	if *streamsimUpdate {
		b, err := json.Marshal(streamsimMeterGolden{Script: streamsimHash(script), Want: got})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(streamsimGoldenPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(streamsimGoldenPath, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	b, err := os.ReadFile(streamsimGoldenPath)
	if err != nil {
		t.Fatalf("golden file: %v (write it with -streamsim.update)", err)
	}
	var g streamsimMeterGolden
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if g.Script != streamsimHash(script) {
		t.Fatal("the script changed: write the golden file again with -streamsim.update")
	}
	if !reflect.DeepEqual(g.Want, got) {
		t.Fatal("rxMeter changed: write the golden file again with -streamsim.update, then make the simulator's copy (call/streamsim_meter_test.go) follow")
	}
	levels := map[Congestion]int{}
	for _, fb := range got {
		levels[fb.Level]++
	}
	if len(levels) < 4 {
		t.Fatalf("the script reaches only %d grades of five: %v", len(levels), levels)
	}
}
