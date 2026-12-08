package relay

import (
	"bytes"
	"io"
	"testing"
	"time"
)

// A direction that ended does not end the circuit: the other one carries on, pauses of the rate
// included, and the circuit is still watched until it has been idle for too long.
func TestAHalfClosedCircuitCarriesOn(t *testing.T) {
	w := newWorld(t, ServerConfig{Limits: Limits{RateBytes: 400 << 10, Idle: time.Second}})
	a, b := w.join(newTNode(t), "10.0.0.1", true), w.join(newTNode(t), "10.0.0.2", true)
	near, err := a.dial(b)
	if err != nil {
		t.Fatal(err)
	}
	far := (<-b.in).Stream
	if err := near.pipe.(interface{ CloseWrite() error }).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if _, err := far.pipe.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("the far end of a half-closed circuit: %v, want the end of the stream", err)
	}

	sent := bytes.Repeat([]byte("circuit!"), 600<<10/8) // past the burst of the rate, so R pauses
	done := make(chan error, 1)
	go func() {
		_, err := far.pipe.Write(sent)
		done <- err
	}()
	_ = near.pipe.SetReadDeadline(time.Now().Add(15 * time.Second))
	got := make([]byte, len(sent))
	if n, err := io.ReadFull(near.pipe, got); err != nil {
		t.Fatalf("the other direction stopped after %d of %d bytes: %v", n, len(sent), err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, sent) {
		t.Fatal("the bytes came out changed")
	}
	if n := w.srv.ActiveCircuits(); n != 1 {
		t.Fatalf("%d circuits with one direction still open, want 1", n)
	}
	waitFor(t, func() bool { return w.srv.ActiveCircuits() == 0 }) // idle: the watch is still there
}
