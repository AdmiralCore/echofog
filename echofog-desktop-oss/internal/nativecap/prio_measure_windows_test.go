//go:build windows

package nativecap

import (
	"os"
	"slices"
	"sync"
	"testing"
	"time"
)

// TestStreamPrioMeasure streams monitor:0 at 1080p60 for a while and says in one line what a busy card does to it
// (E30-GPU-PRIO-1): the share of pictures that found the encoder busy, "submitted to ready" of the encoder, and the
// intervals between the frames as they leave the pacer. The picture itself is not kept. The load and the switch
// (ECHOFOG_STREAM_PRIO) are the caller's.
//
//	ECHOFOG_PRIO_MEASURE=60 go test -run TestStreamPrioMeasure -v ./internal/nativecap/
func TestStreamPrioMeasure(t *testing.T) {
	seconds := envInt("ECHOFOG_PRIO_MEASURE", 0)
	if seconds <= 0 {
		t.Skip("set ECHOFOG_PRIO_MEASURE to the seconds to measure")
	}
	if err := Available(); err != nil {
		t.Skip(err)
	}
	const fps, warm = 60, 3
	var mu sync.Mutex
	var left []time.Time // when the last packet of each frame left
	s, err := Start(Options{Source: "monitor:0", Width: 1920, Height: 1080, FPS: fps, BitrateKbps: 12000, Publish: func(p []byte) {
		if len(p) > 1 && p[1]&0x80 != 0 { // the RTP marker ends a frame
			mu.Lock()
			left = append(left, time.Now())
			mu.Unlock()
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	time.Sleep(warm * time.Second)
	first := s.Stats()
	mu.Lock()
	left = left[:0]
	mu.Unlock()
	var ready []float64
	worst, readyMax := 0.0, 0.0
	pstates := map[int]int{}
	for range seconds {
		time.Sleep(time.Second)
		st := s.Stats()
		ready = append(ready, st.Steps.ReadyP95Ms)
		worst, readyMax = max(worst, st.Steps.ReadyP95Ms), max(readyMax, st.Steps.ReadyMaxMs)
		if st.GPU != nil {
			pstates[st.GPU.PState]++
		}
	}
	last := s.Stats()
	mu.Lock()
	defer mu.Unlock()
	var gaps []float64
	long := 0
	for i := 1; i < len(left); i++ {
		g := float64(left[i].Sub(left[i-1])) / 1e6
		gaps = append(gaps, g)
		if g > 1.5*1000/fps {
			long++
		}
	}
	if len(gaps) == 0 {
		t.Fatal("no frames left the pacer")
	}
	slices.Sort(gaps)
	slices.Sort(ready)
	captured, encoded, skipped := last.Captured-first.Captured, last.Encoded-first.Encoded, last.Skipped-first.Skipped
	t.Logf("RESULT prio=%q size=%dx%d fps=%d captured/s=%.1f out/s=%.1f skipped=%d skipped%%=%.2f readyP95med=%.1f readyP95worst=%.1f readyMax=%.1f outP95=%.1f outP99=%.1f outMax=%.1f outLong%%=%.2f pstates=%v",
		os.Getenv(streamPrioEnv), last.Width, last.Height, last.FPS, float64(captured)/float64(seconds), float64(encoded)/float64(seconds),
		skipped, 100*float64(skipped)/float64(max(skipped+encoded, 1)), ready[len(ready)/2], worst, readyMax,
		gaps[len(gaps)*95/100], gaps[len(gaps)*99/100], gaps[len(gaps)-1], 100*float64(long)/float64(len(gaps)), pstates)
}
