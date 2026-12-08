package relay

import (
	"net"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

// The datagrams of a relayed path travel in one reliable stream, so the connection inside a circuit
// must drop the stale ones (what the age does is tested in package mux). CALL-RELAY-1b, F2.
func TestCircuitDropsStaleDatagrams(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	c := NewCircuit(a, [32]byte{}, 1, false)
	defer c.Close()
	c.StartSealing(&mux.Sealer{}, 0)
	if c.conn == nil || c.conn.DatagramMaxAge() != datagramMaxAge || datagramMaxAge <= 0 {
		t.Fatal("a circuit's connection keeps datagrams however old")
	}
}
