package relay

import (
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

// offerCounter is a carrier that counts the call media it is told about, as the QUIC carrier does
// for its media floor.
type offerCounter struct {
	mux.Carrier
	n *atomic.Int64
}

func (c offerCounter) OfferMedia(n int) { c.n.Add(int64(n)) }

// The media of a relayed call travels in the circuit's stream, so the caller's circuit passes what
// it offers itself to the carrier of that stream (CALL-RELAY-1). R passes nothing on: a floor fed by
// what R forwards grows with what the floor itself lets through, and it took a neighbour's share of
// the line (CALL-RELAY-1 acceptance, F1). The floor stays what this side itself offers.
func TestCircuitPassesItsOwnMediaAndTheRelayPassesNone(t *testing.T) {
	var fromA, towardB, towardA atomic.Int64
	w := newWorld(t, ServerConfig{})
	w.wrapNode = func(ip string, c mux.Carrier) mux.Carrier {
		if ip == "192.0.2.10" {
			return offerCounter{c, &fromA}
		}
		return c
	}
	w.wrapR = func(ip string, c mux.Carrier) mux.Carrier {
		switch ip {
		case "192.0.2.10":
			return offerCounter{c, &towardA}
		case "192.0.2.11":
			return offerCounter{c, &towardB}
		}
		return c
	}
	a := w.join(newTNode(t), "192.0.2.10", true)
	b := w.join(newTNode(t), "192.0.2.11", true)

	circ, err := a.dial(b)
	if err != nil {
		t.Fatalf("dial through R: %v", err)
	}
	t.Cleanup(func() { _ = circ.Close() })
	var in Inbound
	select {
	case in = <-b.in:
	case <-time.After(10 * time.Second):
		t.Fatal("B got no circuit")
	}

	mux.OfferMedia(circ, 1234)
	if got := fromA.Load(); got != 1234 {
		t.Fatalf("the carrier of A's leg heard of %d bytes of media, want 1234", got)
	}

	out, err := circ.OpenStream(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	other, err := in.Stream.AcceptStream(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, 8000)
	before := towardB.Load()
	if _, err := out.Write(payload); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(other, payload); err != nil {
		t.Fatalf("B reads what A sent: %v", err)
	}
	if got := towardB.Load() - before; got != 0 {
		t.Fatalf("R told the carrier toward B of %d bytes it forwarded: it must feed no floor with them", got)
	}
	if got := towardA.Load(); got != 0 {
		t.Fatalf("R told the carrier toward A of %d bytes of media", got)
	}
}
