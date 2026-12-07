package mailbox

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/retry"
)

type deadDial struct{ n atomic.Int32 }

func (d *deadDial) Dial(context.Context, [32]byte) (Conn, error) {
	d.n.Add(1)
	return nil, context.DeadlineExceeded
}

// A wake does not send every node to its anchor at the same instant: a pause of its own comes first.
func TestAfterAWakeTheAnchorIsDialedAfterAPauseOfItsOwn(t *testing.T) {
	w := newWorld(t)
	r, _ := w.receiverWith(t, func([]byte) bool { return true }, nil, func() [][32]byte { return [][32]byte{w.m.device} })
	_ = r.Tick(context.Background()) // the queues exist
	dead := &deadDial{}
	r.cfg.Dial = dead
	type timer struct {
		d  time.Duration
		ch chan time.Time
	}
	timers := make(chan timer, 64)
	r.cfg.After = func(d time.Duration) <-chan time.Time {
		ch := make(chan time.Time, 1)
		timers <- timer{d, ch}
		return ch
	}
	// short: the pause of a return or of a first failed dial, not the upkeep of the queues
	short := func(what string) timer {
		t.Helper()
		for {
			select {
			case tm := <-timers:
				if tm.d <= retry.ReturnSpread {
					return tm
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("no pause %s", what)
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx) }()
	defer func() { cancel(); <-done }()
	short("after the failed dial")
	was := dead.n.Load()
	r.Wake()
	own := short("after the wake")
	if n := dead.n.Load(); n != was {
		t.Fatalf("dialed %d times before its own pause was over", n-was)
	}
	own.ch <- time.Time{}
	waitFor(t, "the dial after the pause", func() bool { return dead.n.Load() > was })
}
