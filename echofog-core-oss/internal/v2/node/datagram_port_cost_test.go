package node

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// STREAM-METRICS-1a: a datagram passes the media port, counted and gauged, without an allocation.
func TestMediaPortCountingDoesNotAllocate(t *testing.T) {
	_, p := mediaPort(t)
	msg := Datagram{Type: frame.DgramCallVideo, Payload: make([]byte, 1200)}
	ctx := context.Background()
	if n := testing.AllocsPerRun(1000, func() {
		p.offer(msg)
		if _, err := p.Receive(ctx); err != nil {
			t.Fatal(err)
		}
	}); n != 0 {
		t.Fatalf("%v allocations a packet", n)
	}
}

func BenchmarkMediaPortPass(b *testing.B) {
	broker := newDatagramBroker(&Runtime{})
	p := broker.add(callMediaTypes)
	defer p.Close()
	msg := Datagram{Type: frame.DgramCallVideo, Payload: make([]byte, 1200)}
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		p.offer(msg)
		if _, err := p.Receive(ctx); err != nil {
			b.Fatal(err)
		}
	}
}
