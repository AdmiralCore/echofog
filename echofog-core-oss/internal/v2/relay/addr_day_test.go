package relay

import (
	"io"
	"testing"
	"time"
)

// New keys do not make a new day of traffic: one address sends at most three times what one node may.
func TestPerAddressDayLimit(t *testing.T) {
	clk := newFakeClock(dayStart(testDay))
	w := newWorld(t, ServerConfig{Clock: clk, Limits: Limits{PerPeerDay: 3000, Idle: 24 * time.Hour}})
	b := w.join(newTNode(t), "10.0.0.2", true)
	chunk := make([]byte, 2000)
	// sends 2000 bytes under a new key and says whether the relay passed them
	send := func(ip string) bool {
		a := w.join(newTNode(t), ip, true)
		circ, err := a.dial(b)
		if err != nil {
			t.Fatal(err)
		}
		in := <-b.in
		_, _ = circ.pipe.Write(chunk)
		_ = in.Stream.pipe.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, err = io.ReadFull(in.Stream.pipe, make([]byte, len(chunk)))
		_ = circ.pipe.Close()
		return err == nil
	}
	for i := range 4 {
		if !send("10.0.0.1") {
			t.Fatalf("key %d of the address was stopped below its limit", i+1)
		}
	}
	if send("10.0.0.1") {
		t.Fatal("a fifth key of one address went past three times the limit of a node")
	}
	if !send("10.0.0.3") {
		t.Fatal("another address was stopped with it")
	}
	clk.Advance(24 * time.Hour)
	if !send("10.0.0.1") {
		t.Fatal("the daily budget of the address did not come back")
	}
}
