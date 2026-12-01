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
