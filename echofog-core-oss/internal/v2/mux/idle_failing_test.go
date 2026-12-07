package mux

import (
	"sync"
	"testing"
	"time"
)

// A path that was idle for longer than FailSilence, which is normal between two keepalive PINGs, is
// not failing when data goes on it: it has to be asked first and stay without an answer
// (DIRECT-PATH-SURVIVE).
func TestAnIdlePathIsNotFailingWhenDataIsSentOnIt(t *testing.T) {
	const silence = 300 * time.Millisecond
	pr := fastPair(t, func(a, b *Config) {
		for _, c := range []*Config{a, b} {
			c.Timers.FailSilence, c.Timers.PongMin = silence, 200*time.Millisecond
			c.Timers.KeepaliveMin, c.Timers.KeepaliveMax = 20*time.Second, 20*time.Second
			c.Timers.PathDead = 30 * time.Second
		}
	})
	var mu sync.Mutex
	var notes []PathNote
	pr.a.SetOnPathNote(func(n PathNote) { mu.Lock(); notes = append(notes, n); mu.Unlock() })
	st, err := pr.a.OpenStream(ctxT(t), 3, 2)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		time.Sleep(3 * silence) // nothing goes either way
		st.WriteFrame(0x40, 0, deliver(byte(i+1), "after a pause"))
		time.Sleep(silence)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(notes) != 0 {
		t.Fatalf("a path that answers was noted %d times, first %+v", len(notes), notes[0])
	}
}

// The same pause on a path that is gone is still noticed: the PING that is not answered says so.
func TestAnIdlePathThatIsGoneIsStillFound(t *testing.T) {
	const silence = 300 * time.Millisecond
	pr := fastPair(t, func(a, b *Config) {
		for _, c := range []*Config{a, b} {
			c.Timers.FailSilence, c.Timers.PongMin = silence, 200*time.Millisecond
			c.Timers.KeepaliveMin, c.Timers.KeepaliveMax = 20*time.Second, 20*time.Second
			c.Timers.PathDead = 30 * time.Second
		}
	})
	var mu sync.Mutex
	var notes []PathNote
	pr.a.SetOnPathNote(func(n PathNote) { mu.Lock(); notes = append(notes, n); mu.Unlock() })
	st, err := pr.a.OpenStream(ctxT(t), 3, 2)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * silence)
	pr.path0.tb.frozen.Store(true)
	start := time.Now()
	st.WriteFrame(0x40, 0, deliver(1, "nobody answers"))
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(notes) > 0 })
	if d := time.Since(start); d > 4*silence {
		t.Errorf("found after %v", d)
	}
}
