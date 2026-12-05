package v2api

import (
	"context"
	"testing"
	"time"

	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/stretchr/testify/require"
)

// Eight dead entries whose short pauses end one after another do not make a run each: before the
// first session the runs are at least 5 s apart, and every entry is still tried soon after its pause.
func TestEightDeadEntriesDoNotMakeTheKeeperRunOnEveryPauseEnd(t *testing.T) {
	ctx := context.Background()
	start := time.Unix(1_700_000_000, 0)
	now := start
	var pause [8]time.Duration
	var until, last [8]time.Time
	for i := range pause {
		pause[i] = 10500*time.Millisecond + time.Duration(i)*1285*time.Millisecond
	}
	var longestWait time.Duration
	k := newKeeperForTest(&fakeProbe{fp: "eth", up: true}, &fakeLink{}, func() time.Time { return now })
	runs := 0
	k.cfg.dialEntries = func(context.Context) (int, string) {
		runs++
		for i := range until {
			if now.Before(until[i]) {
				continue
			}
			if !last[i].IsZero() {
				longestWait = max(longestWait, now.Sub(last[i])-pause[i])
			}
			// the pauses of the first run are out of step: the dials of a run end one by one
			opened := now.Add(time.Duration(i) * 700 * time.Millisecond)
			last[i], until[i] = now, opened.Add(pause[i])
		}
		return 0, v2node.FailNoAnswer
	}
	k.cfg.entryRetry = func() (time.Duration, bool) {
		var wait time.Duration
		found := false
		for i := range until {
			if d := until[i].Sub(now); d > 0 && (!found || d < wait) {
				wait, found = d, true
			}
		}
		return wait, found
	}

	for now.Before(start.Add(60 * time.Second)) {
		k.step(ctx, now)
		if due, ok := k.untilNext(now); ok && due < time.Second {
			now = now.Add(due)
		} else {
			now = now.Add(time.Second)
		}
	}
	require.LessOrEqual(t, runs, 13)
	require.GreaterOrEqual(t, runs, 4)
	require.LessOrEqual(t, longestWait, 11*time.Second, "an entry is tried again soon after its pause")
}
