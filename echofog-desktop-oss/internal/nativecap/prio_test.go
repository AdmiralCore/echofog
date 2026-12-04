package nativecap

import (
	"sync/atomic"
	"testing"
	"time"
)

// The pacer's goroutine takes its place before it sends anything and gives it back when it ends (E30-GPU-PRIO-1).
func TestPacerEntersItsGoroutine(t *testing.T) {
	var entered, left, early atomic.Int32
	sent := make(chan struct{}, 1)
	p := newPacer(func([]byte) {
		if entered.Load() != 1 {
			early.Add(1)
		}
		select {
		case sent <- struct{}{}:
		default:
		}
	}, 1_000_000)
	p.enter = func() func() {
		entered.Add(1)
		return func() { left.Add(1) }
	}
	p.start()
	p.push([][]byte{{1, 2, 3}})
	select {
	case <-sent:
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was sent")
	}
	if left.Load() != 0 {
		t.Fatal("the place was given back under a running pacer")
	}
	p.close()
	if entered.Load() != 1 || left.Load() != 1 || early.Load() != 0 {
		t.Fatalf("entered %d, left %d, sent before entering %d", entered.Load(), left.Load(), early.Load())
	}
}
