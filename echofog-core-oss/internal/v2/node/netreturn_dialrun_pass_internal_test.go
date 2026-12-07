package node

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/session"
)

type stepClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *stepClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *stepClock) AfterFunc(time.Duration, func()) carrier.Timer { return stoppedTimer{} }

func (c *stepClock) step() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(time.Second)
}

type stoppedTimer struct{}

func (stoppedTimer) Stop() bool { return true }

// A pass over the candidates names one pair twice, a line of the entry list and the card of the same
// node, and both are refused at once; the pass goes on with others for some seconds. The network
// keeps changing (acceptance of NETWORK-RETURN-1c, B2). The pair gets what it gets from one caller:
// the two of the carrier limit, one thirty seconds later, and then one in thirty seconds.
func TestDialRunsInAFlappingNetworkCostAPairOneAttemptAWindow(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ every, pass int }{{3, 8}, {7, 8}, {3, 20}, {1, 8}} {
		t.Run(fmt.Sprintf("an event every %d s, a pass of %d s", tc.every, tc.pass), func(t *testing.T) {
			clk := &stepClock{t: time.Unix(1_800_000_000, 0)}
			r := &Runtime{policy: session.NewPathPolicy(session.PathPolicyConfig{Clock: clk})}
			pair := session.Pair{Host: "203.0.113.10"}
			var (
				attempts []int
				end      func()
				ends     int
			)
			for second := 0; second < 150; second++ {
				if second%tc.every == 0 {
					r.policy.Forgive()
				}
				if end != nil && second >= ends {
					end()
					end = nil
				}
				if end == nil {
					ctx, done := r.BeginDialRun(context.Background())
					tried := false
					for candidate := 0; candidate < 2; candidate++ {
						epoch := r.policy.Epoch()
						if r.policy.Acquire(pair) == nil {
							attempts, tried = append(attempts, second), true
							r.penalizeDialed(ctx, pair, epoch)
						}
					}
					if tried {
						end, ends = done, second+tc.pass
					} else {
						done()
					}
				}
				clk.step()
			}
			for from := 0; from < 150; from++ {
				n := 0
				for _, at := range attempts {
					if at >= from && at < from+60 {
						n++
					}
				}
				limit := 2
				if from == 0 {
					limit = 3
				}
				if n > limit {
					t.Fatalf("%d attempts in the 60 s from %d, want at most %d: at %v", n, from, limit, attempts)
				}
			}
		})
	}
}

// Two dials that began before the first failure are both still out when one of them fails and the
// network changes: the pair has no new attempt until the other is resolved, and then one.
func TestTwoDialsOutBeforeTheFirstFailureLeaveOneAttemptAfterThem(t *testing.T) {
	t.Parallel()
	clk := &stepClock{t: time.Unix(1_800_000_000, 0)}
	r := &Runtime{policy: session.NewPathPolicy(session.PathPolicyConfig{Clock: clk})}
	pair := session.Pair{Host: "203.0.113.10"}
	epoch := r.policy.Epoch()
	for i := 0; i < 2; i++ {
		if err := r.policy.Acquire(pair); err != nil {
			t.Fatal(err)
		}
	}
	r.policy.PenalizeSince(pair, epoch)
	for i := 0; i < 31; i++ {
		clk.step()
	}
	r.policy.Forgive()
	if r.policy.Acquire(pair) == nil {
		t.Fatal("a new attempt while one from before is still out")
	}
	r.policy.PenalizeSince(pair, epoch) // the second of the old ones fails
	for i := 0; i < 31; i++ {
		clk.step()
	}
	r.policy.Forgive()
	got := 0
	for i := 0; i < 2; i++ {
		if r.policy.Acquire(pair) == nil {
			got++
		}
	}
	if got != 1 {
		t.Fatalf("%d new attempts after both old ones, want 1", got)
	}
}

// The penalty of a failure waits for the end of a long pass, and the network changes before that:
// the pair has failed all the same, and two who dial it then get one attempt between them.
func TestAPutOffFailureCountsForALiftingDuringThePass(t *testing.T) {
	t.Parallel()
	clk := &stepClock{t: time.Unix(1_800_000_000, 0)}
	r := &Runtime{policy: session.NewPathPolicy(session.PathPolicyConfig{Clock: clk})}
	pair := session.Pair{Host: "203.0.113.10"}
	r.policy.Forgive()
	ctx, end := r.BeginDialRun(context.Background())
	defer end()
	epoch := r.policy.Epoch()
	if err := r.policy.Acquire(pair); err != nil {
		t.Fatal(err)
	}
	r.penalizeDialed(ctx, pair, epoch)
	for i := 0; i < 31; i++ {
		clk.step()
	}
	r.policy.Forgive() // the pass is still on its other candidates
	got := 0
	for i := 0; i < 2; i++ {
		if r.policy.Acquire(pair) == nil {
			got++
		}
	}
	if got != 1 {
		t.Fatalf("%d attempts after the change, want 1", got)
	}
}
