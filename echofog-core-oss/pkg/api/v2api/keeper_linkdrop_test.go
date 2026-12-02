package v2api

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type runMark struct{}

// With no entry and no card there is nothing to dial: the state says so instead of "connecting",
// the window gets the change once, and the first entry is dialed at once (LINK-DROP-EMPTY-1).
func TestKeeperSaysNoEntryWhenThereIsNothingToDial(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	probe := &fakeProbe{fp: "wifi-a", up: true}
	link := &fakeLink{}
	k := newKeeperForTest(probe, link, func() time.Time { return now })
	var mu sync.Mutex
	route := false
	var seen []LinkState
	k.cfg.hasRoute = func() bool { return route }
	k.cfg.onChange = func(st LinkStatus) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, st.State)
	}

	for range 3 {
		k.step(ctx, now)
		now = now.Add(5 * time.Second)
	}
	require.Equal(t, LinkStatus{State: LinkNoEntry}, k.Status())
	require.Zero(t, link.dialsDone(), "nothing to dial")
	require.Equal(t, []LinkState{LinkNoEntry}, seen)

	route = true
	k.step(ctx, now)
	require.Equal(t, 1, link.dialsDone(), "the first entry is dialed at once")
	require.Equal(t, LinkConnecting, k.Status().State)
	require.Equal(t, LinkConnecting, seen[len(seen)-1])
}

// A dial run that leaves nothing to dial (the last entry was removed during it) ends in no-entry.
func TestKeeperDialWithNothingLeftEndsInNoEntry(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	k := newKeeperForTest(&fakeProbe{fp: "wifi-a", up: true}, &fakeLink{}, func() time.Time { return now })
	k.cfg.hasRoute = func() bool { return false }
	k.up = true
	k.DialNow(context.Background())
	require.Equal(t, LinkNoEntry, k.Status().State)
}

// One pass of the keeper is one dial run: both its stages dial under the context of the run, and
// the run ends (and pauses what it owes) after both, before the next pass can start.
func TestKeeperDialsOnePassAsOneRun(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	k := newKeeperForTest(&fakeProbe{fp: "wifi-a", up: true}, &fakeLink{}, func() time.Time { return now })
	var trail []string
	stage := func(name string) func(context.Context) (int, string) {
		return func(ctx context.Context) (int, string) {
			if ctx.Value(runMark{}) != nil {
				trail = append(trail, name+" in the run")
			} else {
				trail = append(trail, name)
			}
			return 0, ""
		}
	}
	k.cfg.dialCards, k.cfg.dialEntries = stage("cards"), stage("entries")
	k.cfg.beginRun = func(ctx context.Context) (context.Context, func()) {
		trail = append(trail, "begin")
		return context.WithValue(ctx, runMark{}, true), func() {
			k.mu.Lock()
			running := k.running
			k.mu.Unlock()
			if running {
				trail = append(trail, "end")
			}
		}
	}
	k.up = true
	k.DialNow(context.Background())
	require.Equal(t, []string{"begin", "cards in the run", "entries in the run", "end"}, trail)
}

// The first card or entry after no-entry is dialed at once, whatever backoff the failures before it
// had built up: neither way into no-entry may keep it.
func TestNoEntryForgetsTheBackoff(t *testing.T) {
	for _, through := range []string{"a tick", "the end of a dial"} {
		t.Run(through, func(t *testing.T) {
			ctx := context.Background()
			now := time.Unix(1_700_000_000, 0)
			link := &fakeLink{}
			k := newKeeperForTest(&fakeProbe{fp: "wifi-a", up: true}, link, func() time.Time { return now })
			k.cfg.minBackoff, k.cfg.maxBackoff = 10*time.Minute, 40*time.Minute
			route := true
			k.cfg.hasRoute = func() bool { return route }

			k.step(ctx, now) // fails: the next pass is ten minutes away
			require.Equal(t, 1, link.dialsDone())
			now = now.Add(2 * time.Minute) // the traffic budget of a minute is free again
			if through == "a tick" {
				route = false
				k.step(ctx, now)
			} else {
				k.cfg.dialEntries = func(c context.Context) (int, string) {
					route = false // the last entry is removed during the run
					return link.dial(c)
				}
				k.DialNow(ctx)
				k.cfg.dialEntries = link.dial
				now = now.Add(2 * time.Minute)
			}
			require.Equal(t, LinkNoEntry, k.Status().State)
			dials := link.dialsDone()

			route = true
			k.step(ctx, now)
			require.Equal(t, dials+1, link.dialsDone(), "dialed at once")
			require.Equal(t, 10*time.Minute, k.backoff, "the backoff starts over")
		})
	}
}
