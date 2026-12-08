package nativecap

import (
	"testing"
	"time"
)

// CAPTURE-FIX-3 item 1: the step figures of a second: averages and maxima of the convert and encode steps, the loop's
// busy share, and the count of sends. The second is published when a full second has passed.
func TestStepTimingRollsEverySecond(t *testing.T) {
	var st stepTiming
	t0 := time.Unix(0, 0)
	if _, ok := st.Roll(t0); ok {
		t.Fatal("the first look starts the count, it publishes nothing")
	}
	st.addConvert(2 * time.Millisecond)
	st.addEncode(20 * time.Millisecond)
	st.addEncode(10 * time.Millisecond)
	st.addBusy(500 * time.Millisecond)
	out, ok := st.Roll(t0.Add(time.Second))
	if !ok {
		t.Fatal("a full second has passed: the figures are published")
	}
	if out.EncodeAvgMs != 15 || out.EncodeMaxMs != 20 {
		t.Fatalf("encode avg %.1f max %.1f, want 15 and 20", out.EncodeAvgMs, out.EncodeMaxMs)
	}
	if out.ConvertAvgMs != 2 || out.ConvertMaxMs != 2 {
		t.Fatalf("convert avg %.1f max %.1f, want 2 and 2", out.ConvertAvgMs, out.ConvertMaxMs)
	}
	if out.LoopBusyPct != 50 {
		t.Fatalf("loop busy %.1f%%, want 50%%", out.LoopBusyPct)
	}
	if out.Sends != 2 {
		t.Fatalf("sends %d, want 2 (the encodes)", out.Sends)
	}
}

// the next second starts empty: the previous second\'s figures do not carry over
func TestStepTimingStartsTheNextSecondEmpty(t *testing.T) {
	var st stepTiming
	t0 := time.Unix(0, 0)
	st.Roll(t0)
	st.addEncode(30 * time.Millisecond)
	st.Roll(t0.Add(time.Second))
	out, ok := st.Roll(t0.Add(2 * time.Second))
	if !ok || out.Sends != 0 || out.EncodeMaxMs != 0 {
		t.Fatalf("an empty second: ok=%v sends=%d max=%.1f", ok, out.Sends, out.EncodeMaxMs)
	}
}

// E30-ENC-LAT-1: the figures of the frames that came out in a second: submitted to ready (95th percentile and largest),
// submitted to taken, and the deepest the encoder's queue was; the next second starts empty.
func TestStepTimingKeepsTheEncoderLatencyOfTheSecond(t *testing.T) {
	var st stepTiming
	t0 := time.Unix(0, 0)
	st.Roll(t0)
	for i := 1; i <= 100; i++ {
		st.addOut(time.Duration(i)*time.Millisecond, time.Duration(i+2)*time.Millisecond, 1+i%3)
	}
	out, ok := st.Roll(t0.Add(time.Second))
	if !ok {
		t.Fatal("a full second has passed")
	}
	if out.ReadyP95Ms != 96 || out.ReadyMaxMs != 100 || out.TakenMaxMs != 102 || out.DepthMax != 3 {
		t.Fatalf("ready p95 %v max %v, taken max %v, depth %d; want 96, 100, 102, 3", out.ReadyP95Ms, out.ReadyMaxMs, out.TakenMaxMs, out.DepthMax)
	}
	out, _ = st.Roll(t0.Add(2 * time.Second))
	if out.ReadyP95Ms != 0 || out.ReadyMaxMs != 0 || out.TakenMaxMs != 0 || out.DepthMax != 0 {
		t.Fatalf("an empty second carries nothing over: %+v", out)
	}
}

// a synchronous encoder does not say when a frame was ready: the ready figures stay absent, taken and depth are there
func TestStepTimingWithoutAReadySignal(t *testing.T) {
	var st stepTiming
	t0 := time.Unix(0, 0)
	st.Roll(t0)
	st.addOut(0, 7*time.Millisecond, 1)
	out, _ := st.Roll(t0.Add(time.Second))
	if out.ReadyP95Ms != 0 || out.ReadyMaxMs != 0 || out.TakenMaxMs != 7 || out.DepthMax != 1 {
		t.Fatalf("%+v", out)
	}
}
