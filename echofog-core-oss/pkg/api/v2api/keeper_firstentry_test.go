package v2api

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// While the node never had a session the keeper dials a listed entry again when its short pause
// ends: neither its own growing pause nor the budget of two runs a minute holds that back.
func TestKeeperDialsAListedEntryWhenItsPauseEnds(t *testing.T) {
	ctx := context.Background()
	start := time.Unix(1_700_000_000, 0)
	now := start
	probe := &fakeProbe{fp: "eth", up: true}
	link := &fakeLink{}
	k := newKeeperForTest(probe, link, func() time.Time { return now })
	k.cfg.entryRetry = func() (time.Duration, bool) { return 19500 * time.Millisecond, true }

	var at []time.Duration
	for now.Before(start.Add(59 * time.Second)) {
		before := link.dialsDone()
		k.step(ctx, now)
		if link.dialsDone() > before {
			at = append(at, now.Sub(start))
		}
		if due, ok := k.untilNext(now); ok && due < time.Second {
			now = now.Add(due)
		} else {
			now = now.Add(time.Second)
		}
	}
	require.Len(t, at, 3, "dials at %v", at)
	require.LessOrEqual(t, at[1], 20*time.Second)
	require.GreaterOrEqual(t, at[1], 19500*time.Millisecond, "no run while the pair is closed")
	require.Zero(t, k.backoff)
}
