package mux

import (
	"net"
	"sync"
	"testing"
	"time"
)

// With the stream shut, datagrams of every class pile up in the circuit's queue; when it opens they go
// audio first, then the base layer, then the upper layers, and when the queue was full the upper layers
// were what it dropped.
func TestConnWritesAudioFirstAndDropsUpperLayersWhenFull(t *testing.T) {
	a, b := net.Pipe()
	gate := newGatedConn(a)
	sender := NewConn(gate, ConnConfig{Client: true, DatagramQueue: 6, DatagramMaxAge: time.Hour})
	receiver := NewConn(b, ConnConfig{})
	t.Cleanup(func() { sender.Close(); receiver.Close() })
	ctx := ctxT(t)

	var mu sync.Mutex
	var got []byte
	go func() {
		for {
			d, err := receiver.ReceiveDatagram(ctx)
			if err != nil {
				return
			}
			mu.Lock()
			got = append(got, d[0])
			mu.Unlock()
		}
	}()
	// the connection's first write may be in flight: let it go through before the stream shuts
	gate.shut()
	time.Sleep(50 * time.Millisecond)
	send := func(tag byte, c Class) {
		if err := sender.SendDatagramClass([]byte{tag}, c); err != nil {
			t.Fatal(err)
		}
	}
	// the queue holds six: upper layers fill it, then base and audio arrive and push them out
	for _, tag := range []byte("uuuuuu") {
		send(tag, ClassUpper)
	}
	send('b', ClassBase)
	send('b', ClassBase)
	send('a', ClassAudio)
	send('a', ClassAudio)
	send('u', ClassUpper) // nothing in the queue is less important: dropped
	if loss := sender.DatagramLoss(); loss.QueueFull < 5 {
		t.Fatalf("the queue counts %d drops, want at least 5 (4 upper layers made room, 1 refused)", loss.QueueFull)
	}
	gate.release()
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n >= 6 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if string(got) != "aabbuu" {
		t.Fatalf("arrived %q, want %q: audio, base layer, then the upper layers that were left", got, "aabbuu")
	}
}
