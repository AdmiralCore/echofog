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
	gate.shut()
	send := func(tag byte, c Class) {
		if err := sender.SendDatagramClass([]byte{tag}, c); err != nil {
			t.Fatal(err)
		}
	}
	// The writer takes what is queued when it wakes and then stays blocked in the shut stream: a first
	// datagram makes it take one (the plug), and only what comes after it piles up in the queue. Waiting
	// until the plug has left the queue makes the count below what it says, however slow the machine.
	send('p', ClassAudio)
	deadline0 := time.Now().Add(3 * time.Second)
	for {
		sender.mu.Lock()
		n := len(sender.dgramQ)
		sender.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline0) {
			t.Fatal("the writer did not take the plug")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // and is blocked in the write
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
		if n >= 7 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if string(got) != "paabbuu" {
		t.Fatalf("arrived %q, want %q: the plug, then audio, base layer, then the upper layers that were left", got, "paabbuu")
	}
}
