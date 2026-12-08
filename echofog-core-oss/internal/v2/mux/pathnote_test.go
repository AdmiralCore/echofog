package mux

import (
	"sync"
	"testing"
	"time"
)

func TestAPathThatStopsAnsweringIsNotedWithTheThresholdAndAgainWhenItAnswers(t *testing.T) {
	pr := fastPair(t, func(a, b *Config) {
		for _, c := range []*Config{a, b} {
			c.Timers.PathDead = 30 * time.Second
		}
	})
	var mu sync.Mutex
	var notes []PathNote
	pr.a.SetOnPathNote(func(n PathNote) { mu.Lock(); notes = append(notes, n); mu.Unlock() })
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(notes) }
	st, err := pr.a.OpenStream(ctxT(t), 3, 2)
	if err != nil {
		t.Fatal(err)
	}
	pr.path0.tb.frozen.Store(true)
	st.WriteFrame(0x40, 0, deliver(1, "nobody answers"))
	waitFor(t, func() bool { return count() >= 1 })
	pr.path0.tb.frozen.Store(false)
	waitFor(t, func() bool { return count() >= 2 })
	mu.Lock()
	defer mu.Unlock()
	down, up := notes[0], notes[1]
	if !down.Failing || down.Threshold <= 0 || (down.Trigger != "no-pong" && down.Trigger != "silence") || down.SID != pr.a.SID() {
		t.Fatalf("the first note %+v", down)
	}
	if up.Failing || up.After <= 0 {
		t.Fatalf("the second note %+v", up)
	}
}
