package node

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/session"
)

// Where the two rules meet: the penalty a dial run puts off to its end, and a change of the network
// that comes in between (session/forgive.go).

func dialRunStand(t *testing.T) (*Runtime, session.Pair, func() bool) {
	t.Helper()
	r := &Runtime{policy: session.NewPathPolicy(session.PathPolicyConfig{})}
	pair := session.Pair{Host: "203.0.113.10"}
	return r, pair, func() bool { _, paused := r.policy.Backoff(pair); return paused }
}

// takeAndFail takes a slot and fails the dial of epoch inside the run of ctx.
func takeAndFail(t *testing.T, r *Runtime, ctx context.Context, pair session.Pair, epoch uint64) {
	t.Helper()
	if err := r.policy.Acquire(pair); err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	r.penalizeDialed(ctx, pair, epoch)
}

func TestDialRunOwesItsPenaltyWhenTheNetworkStayed(t *testing.T) {
	t.Parallel()
	r, pair, paused := dialRunStand(t)
	ctx, end := r.BeginDialRun(context.Background())
	takeAndFail(t, r, ctx, pair, r.policy.Epoch())
	if paused() {
		t.Fatal("the pair is closed before the end of the run")
	}
	end()
	if !paused() {
		t.Fatal("the end of the run left no pause")
	}
}

func TestDialRunDebtGoesWithTheNetworkItWasEarnedOn(t *testing.T) {
	t.Parallel()
	r, pair, paused := dialRunStand(t)
	ctx, end := r.BeginDialRun(context.Background())
	takeAndFail(t, r, ctx, pair, r.policy.Epoch())
	r.policy.Forgive() // the network changes before the run is over
	end()
	if paused() {
		t.Fatal("a failure from before the change closed the pair after it")
	}
	if n := r.policy.Open(pair); n != 0 {
		t.Fatalf("%d carriers counted, want none", n)
	}
}

// A dial that had the attempt of a lifting and was overtaken closes its pair at once: waiting for
// the end of the run would let every further candidate of the run try the pair again.
func TestOvertakenDialDoesNotWaitForTheEndOfItsRun(t *testing.T) {
	t.Parallel()
	r, pair, paused := dialRunStand(t)
	r.policy.Forgive() // a lifting
	ctx, end := r.BeginDialRun(context.Background())
	defer end()
	epoch := r.policy.Epoch()
	if err := r.policy.Acquire(pair); err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	r.policy.Forgive() // the next event comes while the dial is out
	r.penalizeDialed(ctx, pair, epoch)
	if !paused() {
		t.Fatal("the pair stays open until the end of the run")
	}
}
