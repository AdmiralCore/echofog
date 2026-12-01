package callnet

import (
	"testing"
	"time"
)

// STREAM-METRICS-1a: what is counted on every packet costs no allocation and, at the rate a 4K60
// stream sends, a negligible share of a CPU.
func TestBurstMeterDoesNotAllocate(t *testing.T) {
	var m burstMeter
	now := time.Unix(1000, 0)
	if n := testing.AllocsPerRun(1000, func() { now = now.Add(time.Millisecond); m.add(now) }); n != 0 {
		t.Fatalf("%v allocations a packet", n)
	}
}

func BenchmarkBurstMeter(b *testing.B) {
	var m burstMeter
	b.ReportAllocs()
	for b.Loop() {
		m.add(time.Now())
	}
}
