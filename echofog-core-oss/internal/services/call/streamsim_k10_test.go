package call

import "testing"

// PIC-KF-1: the trace of a stream with a keyframe every 10 s (the source's periodic request is 10 s), made from the
// stand's 1080p60-k2 trace, plays through the rate control like the k2 one.
func TestStreamSim_TraceK10(t *testing.T) {
	tr := loadSimTrace(t, "1080p60-k10")
	if tr.Fps != 60 || len(tr.Frames) != 3600 {
		t.Fatalf("trace 1080p60-k10: %d fps, %d frames", tr.Fps, len(tr.Frames))
	}
	keys := 0
	for i, f := range tr.Frames {
		if f.K {
			keys++
			if i%600 != 0 {
				t.Fatalf("a keyframe at frame %d: not on the ten second beat", i)
			}
		} else if i%600 == 0 {
			t.Fatalf("frame %d is not a keyframe", i)
		}
	}
	if keys != 6 {
		t.Fatalf("%d keyframes in 60 s, want 6", keys)
	}
	k2 := loadSimTrace(t, "1080p60-k2")
	if r := tr.Kbps / k2.Kbps; r < 0.97 || r > 1.01 {
		t.Fatalf("k10 carries %.0f kbit/s against k2's %.0f", tr.Kbps, k2.Kbps)
	}
	if ratio := tr.avgKey / (tr.Kbps * 125 / 60); ratio < 4 || ratio > 5.5 {
		t.Fatalf("a keyframe is %.1f mean frames, the stand's are 4.5", ratio)
	}
	rig := newSimRig(t)
	r := runSim(rig, simScenario{Name: "trace k10 clean", Seed: 1, Seconds: 30, Fps: 60, PresetKbps: 12000, Viewers: 1, Trace: tr, KeyEveryS: 10})
	if r.FinalKbps != 12000 || r.Freezes != 0 || r.FpsMedian < 59 {
		t.Fatalf("the k10 trace on a clean link: %s", r.row1b())
	}
}
