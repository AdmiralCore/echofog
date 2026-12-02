package relay

import (
	"net"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

type testKeys struct{ mux.Keys } // only what a sealer asks for

func (testKeys) TransportKeys() ([]byte, []byte) { return make([]byte, 32), make([]byte, 32) }
func (testKeys) Initiator() bool                 { return true }
func (testKeys) SID() [16]byte                   { return [16]byte{} }

// The connection inside a circuit drops datagrams at its queues (full, or too old) and counts them,
// but the circuit did not tell: a call through a relay lost video that no counter showed
// (CALL-RELAY-2a).
func TestCircuitTellsWhatItsQueuesDropped(t *testing.T) {
	a, b := net.Pipe() // nothing reads b: the circuit's stream takes nothing
	defer b.Close()
	c := NewCircuit(a, [32]byte{}, 1, false)
	defer c.Close()
	sealer, err := mux.NewSealer(testKeys{})
	if err != nil {
		t.Fatal(err)
	}
	c.StartSealing(sealer, 0)
	const sent = 3 * mux.DefaultDatagramQueue
	for range sent {
		if err := c.SendDatagram([]byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	if lost := mux.LossOf(c); lost.QueueFull < sent-2*mux.DefaultDatagramQueue {
		t.Fatalf("the circuit tells of %+v, its queue took at most %d of %d", lost, 2*mux.DefaultDatagramQueue, sent)
	}
}

type statsPipe struct{ net.Conn }

func (statsPipe) CarrierName() string { return "ws2" }

func (statsPipe) CarrierStats() (mux.CarrierStats, bool) {
	return mux.CarrierStats{CwndBytes: 7, InflightBytes: 5, LostPackets: 2}, true
}

// A circuit's congestion window is that of the connection it travels in, its datagram queue the one
// inside it (STREAM-METRICS-1a).
func TestCircuitTellsOfTheConnectionUnderItAndItsQueue(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	c := NewCircuit(statsPipe{a}, [32]byte{}, 1, false)
	defer c.Close()
	if s, ok := mux.CarrierStatsOf(c); !ok || s.CwndBytes != 7 || s.LostPackets != 2 {
		t.Fatalf("carrier stats %+v %v", s, ok)
	}
	if got := mux.CarrierNameOf(c); got != "ws2" {
		t.Fatalf("a circuit is carried by what carries its stream, told %q", got)
	}
	sealer, err := mux.NewSealer(testKeys{})
	if err != nil {
		t.Fatal(err)
	}
	c.StartSealing(sealer, 0)
	for range 30 {
		if err := c.SendDatagram([]byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	var q mux.DatagramQueuer = nil
	if v, ok := any(c).(mux.DatagramQueuer); ok {
		q = v
	}
	if q == nil {
		t.Fatal("a circuit tells nothing of its datagram queue")
	}
	if _, peak := q.DatagramQueue(); peak < 10 {
		t.Fatalf("peak %d of 30 datagrams into a stream nothing reads", peak)
	}
}
