package relay

import (
	"bytes"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"
)

// goroutinesOfR counts the goroutines that run code of the relay server.
func goroutinesOfR() int {
	buf := make([]byte, 8<<20)
	n := 0
	for _, g := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
		if strings.Contains(g, "relay.(*Server).") {
			n++
		}
	}
	return n
}

// copyBytesOfR is what the live buffers made by the copiers of the relay server hold: only what
// splice allocates itself, not what it calls.
func copyBytesOfR() int64 {
	runtime.GC()
	runtime.GC()
	recs := make([]runtime.MemProfileRecord, 1<<16)
	n, ok := runtime.MemProfile(recs, false)
	if !ok {
		return -1
	}
	var total int64
	for _, r := range recs[:n] {
		frames := runtime.CallersFrames(r.Stack())
		for {
			f, more := frames.Next()
			if more && strings.HasPrefix(f.Function, "runtime.") {
				continue
			}
			if strings.HasSuffix(f.Function, "relay.(*Server).splice") {
				total += r.InUseBytes()
			}
			break
		}
	}
	return total
}

// An idle stream circuit costs R three goroutines and two small copy buffers; one that carries more
// than a small buffer at a time gets the large one, and loses nothing on the way.
func TestAnIdleCircuitCostsLittle(t *testing.T) {
	old := runtime.MemProfileRate
	runtime.MemProfileRate = 1
	t.Cleanup(func() { runtime.MemProfileRate = old })
	const circuits = 24
	w := newWorld(t, ServerConfig{Limits: Limits{PerSession: 64, PerPair: 64}})
	a, b := w.join(newTNode(t), "10.0.0.1", true), w.join(newTNode(t), "10.0.0.2", true)
	goroutines, copies := goroutinesOfR(), copyBytesOfR()
	var near, far []*Circuit
	for range circuits {
		c, err := a.dial(b)
		if err != nil {
			t.Fatal(err)
		}
		near, far = append(near, c), append(far, (<-b.in).Stream)
	}
	time.Sleep(200 * time.Millisecond)
	if got := goroutinesOfR() - goroutines; got > 3*circuits {
		t.Errorf("%d goroutines of R for %d idle circuits, want at most %d", got, circuits, 3*circuits)
	}
	idle := copyBytesOfR() - copies
	if idle <= 0 || idle > circuits*10<<10 {
		t.Errorf("%d bytes of copy buffers for %d idle circuits, want at most %d", idle, circuits, circuits*10<<10)
	}
	sent := make([]byte, 200<<10)
	for i := range sent {
		sent[i] = byte(i * 7)
	}
	done := make(chan error, 1)
	go func() {
		_, err := near[0].pipe.Write(sent)
		done <- err
	}()
	got := make([]byte, len(sent))
	if _, err := io.ReadFull(far[0].pipe, got); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, sent) {
		t.Fatal("the bytes came out changed")
	}
	if grown := copyBytesOfR() - copies - idle; grown < spliceMax-spliceStart {
		t.Errorf("the copy buffers grew by %d bytes when a circuit carried 200 KiB: it did not get the large one", grown)
	}
	for i := range near {
		_, _ = near[i].Close(), far[i].Close()
	}
	waitFor(t, func() bool { return w.srv.ActiveCircuits() == 0 })
	waitFor(t, func() bool { return goroutinesOfR() <= goroutines })
}
