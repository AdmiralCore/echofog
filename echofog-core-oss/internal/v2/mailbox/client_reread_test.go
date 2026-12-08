package mailbox

import (
	"context"
	"testing"
	"time"
)

// What is left on the anchor is downloaded with every round: when it is much, the rounds are far apart.
func TestMuchThatIsLeftIsNotReadAgainAtOnce(t *testing.T) {
	for _, c := range []struct {
		size int
		want time.Duration
	}{{100, holdPause}, {30 << 10, holdRetry}} {
		w := newWorld(t)
		r, _ := w.receiver(t, func([]byte) bool { return false }, nil)
		_ = r.Tick(context.Background())
		q := r.Queues()[0]
		s := &Sender{Dial: w.n}
		for i := range 3 {
			blob := make([]byte, c.size)
			blob[0] = byte(i)
			if st, err := s.Deposit(context.Background(), w.f.device, w.target(q.Queue[:]), blob); err != nil || st != StatusStored {
				t.Fatalf("deposit: %d %v", st, err)
			}
		}
		paused := make(chan time.Duration, 16)
		r.cfg.After = func(d time.Duration) <-chan time.Time {
			if d == holdPause || d == holdRetry {
				select {
				case paused <- d:
				default:
				}
			}
			return nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { r.Run(ctx); close(done) }()
		select {
		case got := <-paused:
			if got != c.want {
				t.Errorf("%d bytes left: read again after %v, want %v", 3*c.size, got, c.want)
			}
		case <-time.After(20 * time.Second):
			t.Errorf("%d bytes left: no pause", 3*c.size)
		}
		cancel()
		<-done
	}
}
