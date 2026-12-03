//go:build windows

package nativecap

import (
	"testing"
	"time"
)

// frameTiming is one frame of a timing run, times counted from the start of the run (PIC-M-2).
type frameTiming struct {
	due      time.Duration // when a capture at the asked rate would have it
	source   time.Duration // how long getting the frame into a texture took
	submit   time.Duration // when the encoder took it
	out      time.Duration // when it came out
	blocked  bool          // the encoder had no free buffer when the frame was handed over: a live stream skips it
	inFlight int           // frames inside the encoder right after this one went in
}

// timingSum separates the two things "a frame takes 40 ms" can mean: a queue inside the pipeline (latency) and an
// encoder slower than the capture (throughput, frames a live stream would lose).
type timingSum struct {
	Frames      int
	OutFPS      float64 // frames coming out a second, first to last
	LatP50      float64 // ms, submitted to out
	LatP95      float64
	LatMax      float64
	SourceP95   float64 // ms to get a frame into a texture: if over a frame period, the source is slow, not the encoder
	LateP95     float64 // ms, submitted after due
	Blocked     int     // frames that found the encoder full
	InFlightMax int
}

func summarizeTiming(t []frameTiming) timingSum {
	return timingSum{}
}

func TestSummarizeTimingPipelineDelayIsNotLostThroughput(t *testing.T) {
	// 100 frames at 100 fps, each out 30 ms after it went in: three frames inside, none blocked, 100 fps out
	var rows []frameTiming
	for i := 0; i < 100; i++ {
		at := time.Duration(i) * 10 * time.Millisecond
		rows = append(rows, frameTiming{due: at, submit: at, out: at + 30*time.Millisecond, inFlight: min(i+1, 3)})
	}
	s := summarizeTiming(rows)
	if s.Frames != 100 || s.Blocked != 0 || s.InFlightMax != 3 {
		t.Fatalf("%+v", s)
	}
	if s.OutFPS < 99.9 || s.OutFPS > 100.1 {
		t.Fatalf("out fps %v, want 100", s.OutFPS)
	}
	if s.LatP50 != 30 || s.LatP95 != 30 || s.LatMax != 30 || s.SourceP95 != 0 || s.LateP95 != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestSummarizeTimingSlowEncoder(t *testing.T) {
	// asked 100 fps, the encoder lets one out every 20 ms with a queue of two: half the rate, and frames find it full
	var rows []frameTiming
	for i := 0; i < 50; i++ {
		due := time.Duration(i) * 10 * time.Millisecond
		sub := time.Duration(i) * 20 * time.Millisecond
		rows = append(rows, frameTiming{due: due, submit: sub, out: sub + 40*time.Millisecond, blocked: i >= 2, inFlight: 2})
	}
	s := summarizeTiming(rows)
	if s.OutFPS < 49.9 || s.OutFPS > 50.1 {
		t.Fatalf("out fps %v, want 50", s.OutFPS)
	}
	if s.Blocked != 48 || s.LatP95 != 40 {
		t.Fatalf("%+v", s)
	}
}

func TestSummarizeTimingSlowSource(t *testing.T) {
	rows := []frameTiming{
		{due: 0, source: time.Millisecond, submit: 0, out: 5 * time.Millisecond, inFlight: 1},
		{due: 10 * time.Millisecond, source: 25 * time.Millisecond, submit: 35 * time.Millisecond, out: 40 * time.Millisecond, inFlight: 1},
	}
	if s := summarizeTiming(rows); s.SourceP95 != 25 || s.LateP95 != 25 {
		t.Fatalf("source %v late %v, want 25 and 25", s.SourceP95, s.LateP95)
	}
}
