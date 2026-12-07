package mux

import (
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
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

// The chain of the live failure: a relay circuit and a path of the local network, a pause, data, and
// then the relay is gone. The local path was never failing, so it is not asked to prove itself again
// and is not given up: the data goes on it.
func TestTheLocalPathOutlivesAPauseAndTheRelay(t *testing.T) {
	pr, relayID := relayedPair(t, func(a, b *Config) {
		provingTimers(a, b)
		for _, c := range []*Config{a, b} {
			c.Timers.FailSilence, c.Timers.ProveTimeout = 600*time.Millisecond, time.Second
			c.Timers.KeepaliveMin, c.Timers.KeepaliveMax = 20*time.Second, 20*time.Second
		}
	})
	id, _ := bindLocal(t, pr)
	for _, s := range []*Session{pr.a, pr.b} {
		waitFor(t, func() bool { return activeOf(s) == id })
	}
	var mu sync.Mutex
	failed := 0
	for _, s := range []*Session{pr.a, pr.b} {
		s.SetOnPathNote(func(n PathNote) {
			if n.Failing && n.Kind == PathDirect {
				mu.Lock()
				failed++
				mu.Unlock()
			}
		})
	}
	st, err := pr.a.OpenStream(ctxT(t), 3, 2)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	st.WriteFrame(0x40, 0, deliver(1, "after a pause"))
	time.Sleep(300 * time.Millisecond)
	if err := pr.a.AbandonPath(relayID, frame.CodeNoError); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second) // longer than the time a proof is waited for
	for _, s := range []*Session{pr.a, pr.b} {
		if got := activeOf(s); got != id {
			t.Errorf("active path %d, want the local path %d", got, id)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if failed != 0 {
		t.Errorf("the local path was called failing %d times", failed)
	}
}
