//go:build windows

package nativecap

import (
	"testing"
	"time"
)

// E30-ENC-LAT-1: a frame that comes out of the encoder is counted in the second's figures.
func TestAccountFeedsTheEncoderLatency(t *testing.T) {
	s := &Stream{}
	t0 := time.Now()
	s.rollSteps(t0)
	s.account(encodedFrame{ready: 4 * time.Millisecond, took: 6 * time.Millisecond, depth: 2}, t0)
	s.rollSteps(t0.Add(time.Second))
	st := s.Stats().Steps
	if st.ReadyMaxMs != 4 || st.TakenMaxMs != 6 || st.DepthMax != 2 {
		t.Fatalf("ready max %v taken max %v depth %d, want 4, 6, 2", st.ReadyMaxMs, st.TakenMaxMs, st.DepthMax)
	}
}

// the card's state is read without changing anything: a performance state of 0..15 and clocks above zero
func TestReadGPUState(t *testing.T) {
	g, err := readGPUState()
	if err != nil {
		t.Skip(err)
	}
	if g.PState < 0 || g.PState > 15 || g.ClockMHz == 0 || g.MemMHz == 0 || g.VideoMHz == 0 {
		t.Fatalf("%+v", g)
	}
	t.Logf("%+v", g)
}
