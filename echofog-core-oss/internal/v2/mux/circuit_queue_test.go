package mux

import (
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

// gatedConn holds every write back while the gate is shut: a path that takes nothing for a while.
type gatedConn struct {
	net.Conn
	mu   sync.Mutex
	open chan struct{} // closed while writes pass
}

func newGatedConn(c net.Conn) *gatedConn {
	g := &gatedConn{Conn: c, open: make(chan struct{})}
	close(g.open)
	return g
}

func (g *gatedConn) shut() {
	g.mu.Lock()
	g.open = make(chan struct{})
	g.mu.Unlock()
}

func (g *gatedConn) release() {
	g.mu.Lock()
	close(g.open)
	g.mu.Unlock()
}

func (g *gatedConn) Write(p []byte) (int, error) {
	g.mu.Lock()
	open := g.open
	g.mu.Unlock()
	<-open
	return g.Conn.Write(p)
}

// The datagrams of a relayed path travel in one reliable stream. When that stream was slower than
// the media, up to 2048 datagrams waited in the queue and then left all at once ahead of every
// stream: the video came seconds late, and the session's own pings waited behind it until the path
// was given up (CALL-RELAY-1). With a maximum age the stale ones are dropped, and stream data does
// not wait for the whole queue.
func TestConnStaleDatagramsAreDroppedAndStreamsDoNotWaitBehindThem(t *testing.T) {
	a, b := net.Pipe()
	gate := newGatedConn(a)
	sender := NewConn(gate, ConnConfig{Client: true, DatagramMaxAge: 100 * time.Millisecond})
	receiver := NewConn(b, ConnConfig{})
	t.Cleanup(func() { sender.Close(); receiver.Close() })
	ctx := ctxT(t)

	st, err := sender.OpenStream(ctx)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := receiver.AcceptStream(ctx)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var kinds []byte // what arrived, in order: 'o' old, 'f' fresh, 'p' the stream's bytes
	note := func(k byte) { mu.Lock(); kinds = append(kinds, k); mu.Unlock() }
	count := func(k byte) (n int) {
		mu.Lock()
		defer mu.Unlock()
		for _, x := range kinds {
			if x == k {
				n++
			}
		}
		return n
	}
	go func() {
		for {
			d, err := receiver.ReceiveDatagram(ctx)
			if err != nil {
				return
			}
			note(d[0])
		}
	}()
	go func() {
		buf := make([]byte, 4)
		if _, err := io.ReadFull(peer, buf); err == nil {
			note('p')
		}
	}()

	gate.shut()
	old := make([]byte, 1000)
	old[0] = 'o'
	const queued = 600
	for i := 0; i < queued; i++ {
		if err := sender.SendDatagram(old); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	gate.release()
	fresh := make([]byte, 1000)
	fresh[0] = 'f'
	if err := sender.SendDatagram(fresh); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for (count('p') == 0 || count('f') == 0) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if count('p') != 1 || count('f') != 1 {
		t.Fatalf("stream data arrived %d, the fresh datagram %d", count('p'), count('f'))
	}
	time.Sleep(200 * time.Millisecond)
	// Only what was already on its way when the path stopped may still arrive.
	if n := count('o'); n > 80 {
		t.Fatalf("%d of %d stale datagrams were still sent", n, queued)
	}
	if lost := sender.DatagramLoss().QueueFull; lost < uint64(queued-80) {
		t.Fatalf("the dropped datagrams are not counted: %d", lost)
	}
}

// A queue that keeps up loses nothing, whatever its maximum age, and stream data takes its turn
// among the datagrams instead of waiting for the last of them.
func TestConnAgedQueueLosesNothingWhileThePathKeepsUp(t *testing.T) {
	a, b := net.Pipe()
	sender := NewConn(a, ConnConfig{Client: true, DatagramMaxAge: time.Second})
	receiver := NewConn(b, ConnConfig{})
	t.Cleanup(func() { sender.Close(); receiver.Close() })
	ctx := ctxT(t)
	got := make(chan struct{}, 1024)
	go func() {
		for {
			if _, err := receiver.ReceiveDatagram(ctx); err != nil {
				return
			}
			got <- struct{}{}
		}
	}()
	d := make([]byte, 1000)
	for i := 0; i < 500; i++ {
		if err := sender.SendDatagram(d); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 500; i++ {
		select {
		case <-got:
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d of 500 arrived", i)
		}
	}
}
