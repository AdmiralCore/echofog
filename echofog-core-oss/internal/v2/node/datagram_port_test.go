package node

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
)

// The port the call media arrives through held 64 datagrams: a key frame that came at once, after a
// stall on a relayed path, did not fit, and what did not fit was neither delivered nor counted
// (CALL-RELAY-2a). It holds a burst like the queues below it (mux.DefaultDatagramQueue, F7).

func mediaPort(t *testing.T) (*datagramBroker, *datagramPort) {
	t.Helper()
	b := newDatagramBroker(&Runtime{})
	p := b.add(callMediaTypes)
	t.Cleanup(func() { _ = p.Close() })
	return b, p
}

func flood(b *datagramBroker, typ uint64, n, size int) {
	for range n {
		b.deliver(Peer{}, mux.Datagram{Type: typ, Payload: make([]byte, size)})
	}
}

func drainPort(t *testing.T, p *datagramPort) (n, bytes int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for len(p.ch) > 0 {
		d, err := p.Receive(ctx)
		if err != nil {
			t.Fatal(err)
		}
		n, bytes = n+1, bytes+len(d.Payload)
	}
	return n, bytes
}

func TestMediaPortHoldsAKeyFrameBurst(t *testing.T) {
	t.Parallel()
	b, p := mediaPort(t)
	flood(b, frame.DgramCallVideo, 600, 1200)
	if n, _ := drainPort(t, p); n != 600 {
		t.Fatalf("%d of a burst of 600 datagrams reached the call", n)
	}
	if d := p.droppedCount(); d != 0 {
		t.Fatalf("%d counted as dropped", d)
	}
}

func TestMediaPortIsBoundedInBytesAndCountsWhatItDrops(t *testing.T) {
	t.Parallel()
	b, p := mediaPort(t)
	const sent, size = 3000, 2000 // larger than a datagram, so that the bytes bind before the count
	flood(b, frame.DgramCallVideo, sent, size)
	n, bytes := drainPort(t, p)
	if bytes > mux.DefaultDatagramQueueBytes || bytes < mux.DefaultDatagramQueueBytes-size {
		t.Fatalf("the port held %d bytes, its bound is %d", bytes, mux.DefaultDatagramQueueBytes)
	}
	if d := p.droppedCount(); d != uint64(sent-n) {
		t.Fatalf("%d counted as dropped, %d did not arrive", d, sent-n)
	}
	// what was taken makes room again
	flood(b, frame.DgramCallVideo, 100, size)
	if n, _ := drainPort(t, p); n != 100 {
		t.Fatalf("%d of 100 after the queue was taken", n)
	}
}

func TestMediaPortIsBoundedInCount(t *testing.T) {
	t.Parallel()
	b, p := mediaPort(t)
	flood(b, frame.DgramCallAudio, mux.DefaultDatagramQueue+10, 10)
	if n, _ := drainPort(t, p); n != mux.DefaultDatagramQueue {
		t.Fatalf("the port held %d datagrams", n)
	}
	if d := p.droppedCount(); d != 10 {
		t.Fatalf("%d counted as dropped, want 10", d)
	}
}

func TestOtherPortsKeepASmallQueue(t *testing.T) {
	t.Parallel()
	b := newDatagramBroker(&Runtime{})
	p := b.add([]uint64{frame.DgramRelay})
	defer p.Close()
	flood(b, frame.DgramRelay, 200, 10)
	if n, _ := drainPort(t, p); n != portQueue {
		t.Fatalf("a port that is not the call media holds %d datagrams, want %d", n, portQueue)
	}
}

// The port tells how deep its queue is and was since it was last asked (STREAM-METRICS-1a).
func TestMediaPortTellsItsDepth(t *testing.T) {
	t.Parallel()
	b, p := mediaPort(t)
	flood(b, frame.DgramCallVideo, 100, 100)
	if now, peak := p.gauge(); now != 100 || peak != 100 {
		t.Fatalf("100 waiting: now %d, peak %d", now, peak)
	}
	drainPort(t, p)
	if now, peak := p.gauge(); now != 0 || peak != 100 {
		t.Fatalf("drained: now %d, peak since the last read %d", now, peak)
	}
	if now, peak := p.gauge(); now != 0 || peak != 0 {
		t.Fatalf("asked again: now %d, peak %d", now, peak)
	}
}
