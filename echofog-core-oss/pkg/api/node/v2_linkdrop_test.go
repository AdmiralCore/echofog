package node

import (
	"context"
	"encoding/hex"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A node of the user's own entry list is dialed through that list, as on the first entry (Explicit),
// and not through its card under the country policy (LINK-DROP-REDIAL-1). Both dials here reuse
// the live session, so a count of 1 only says which of the two reached for the node.
func TestKeeperLeavesAManualEntryNodeToTheEntryList(t *testing.T) {
	a := newV2Peer(t, "ra")
	b := newV2Peer(t, "rb")
	a.other, b.other = b, a
	a.start()
	b.start()
	aSeesB, _ := befriend(t, a, b)
	_, err := a.api.ChatSend(ChatRef{Kind: "dm", ID: aSeesB}, SendRequest{Text: "до обрыва"})
	require.NoError(t, err)

	a.api.v2l.Lock()
	s := a.api.v2s
	a.api.v2l.Unlock()
	eventually(t, "a holds a live session", func() bool { return s.rt.LiveCount() > 0 })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	joined, _ := s.entry().dialCards(ctx)
	require.Equal(t, 1, joined, "without a manual entry the card of the node is dialed")

	st, err := b.api.GetAccessStatus()
	require.NoError(t, err)
	_, err = s.boot.AddCustom(st.Link)
	require.NoError(t, err)

	joined, _ = s.entry().dialCards(ctx)
	require.Zero(t, joined, "the card of a manual entry node was dialed outside the entry list")
	joined, _ = s.entry().dialEntries(ctx)
	require.Equal(t, 1, joined, "the entry list reaches its node")
}

// An entry line may be older than the card its node published since: when the line gives nothing
// the card is the last try, and its success is not reported as the line's failure.
func TestKeeperFallsBackToTheCardOfAStaleEntry(t *testing.T) {
	a := newV2Peer(t, "sa")
	b := newV2Peer(t, "sb")
	a.other, b.other = b, a
	a.start()
	b.start()
	aSeesB, _ := befriend(t, a, b)
	_, err := a.api.ChatSend(ChatRef{Kind: "dm", ID: aSeesB}, SendRequest{Text: "до обрыва"})
	require.NoError(t, err)

	a.api.v2l.Lock()
	s := a.api.v2s
	a.api.v2l.Unlock()
	eventually(t, "a holds a live session", func() bool { return s.rt.LiveCount() > 0 })
	b.api.v2l.Lock()
	device := b.api.v2s.rt.Self().DeviceID
	b.api.v2l.Unlock()
	// Nothing listens on port 1 of the loopback address: the line is refused at once.
	_, err = s.boot.AddCustom("reality2-tcp://127.0.0.1:1?sni=example.com&mask=" + strings.Repeat("02", 32) +
		"&device=" + hex.EncodeToString(device[:]))
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	joined, class := s.entry().dialEntries(ctx)
	require.Equal(t, 1, joined, "the card of the entry node is the last try")
	require.Empty(t, class)
}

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
	var seen []v2LinkState
	k.cfg.hasRoute = func() bool { return route }
	k.cfg.onChange = func(st v2LinkStatus) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, st.State)
	}

	for range 3 {
		k.step(ctx, now)
		now = now.Add(5 * time.Second)
	}
	require.Equal(t, v2LinkStatus{State: v2LinkNoEntry}, k.status())
	require.Zero(t, link.dialsDone(), "nothing to dial")
	require.Equal(t, []v2LinkState{v2LinkNoEntry}, seen)

	route = true
	k.step(ctx, now)
	require.Equal(t, 1, link.dialsDone(), "the first entry is dialed at once")
	require.Equal(t, v2LinkConnecting, k.status().State)
	require.Equal(t, v2LinkConnecting, seen[len(seen)-1])
}

// A dial run that leaves nothing to dial (the last entry was removed during it) ends in no-entry.
func TestKeeperDialWithNothingLeftEndsInNoEntry(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	k := newKeeperForTest(&fakeProbe{fp: "wifi-a", up: true}, &fakeLink{}, func() time.Time { return now })
	k.cfg.hasRoute = func() bool { return false }
	k.up = true
	k.dialNow(context.Background())
	require.Equal(t, v2LinkNoEntry, k.status().State)
}

type runMark struct{}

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
	k.dialNow(context.Background())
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
				k.dialNow(ctx)
				k.cfg.dialEntries = link.dial
				now = now.Add(2 * time.Minute)
			}
			require.Equal(t, v2LinkNoEntry, k.status().State)
			dials := link.dialsDone()

			route = true
			k.step(ctx, now)
			require.Equal(t, dials+1, link.dialsDone(), "dialed at once")
			require.Equal(t, 10*time.Minute, k.backoff, "the backoff starts over")
		})
	}
}

// "Check" dials the line it is given. Only a line of the user's own list is an entry node's.
func TestCheckedEntryIsListedOnlyForTheUsersOwnLine(t *testing.T) {
	a := newV2Peer(t, "ce")
	a.other = a
	a.start()
	a.api.v2l.Lock()
	s := a.api.v2s
	a.api.v2l.Unlock()
	mask := strings.Repeat("02", 32)
	own := "noise3://192.0.2.60:4430?mask=" + mask
	_, err := s.boot.AddCustom(own)
	require.NoError(t, err)
	for line, want := range map[string]bool{own: true, "noise3://192.0.2.61:4430?mask=" + mask: false} {
		e, err := s.entry().checkedEntry(line)
		require.NoError(t, err)
		require.Equal(t, want, e.Listed, line)
	}
	_, err = s.entry().checkedEntry("not an entry")
	require.Error(t, err)
	require.NotNil(t, s.keep.cfg.beginRun, "the keeper of a running stack dials in runs")
}

// The running stack is wired: a node alone, with an empty built-in list, reports no-entry to the
// network status and to the window's subscription, and leaves it after an entry is added.
func TestALoneNodeReportsNoEntry(t *testing.T) {
	a := newV2Peer(t, "le")
	a.other = a
	var mu sync.Mutex
	var states []string
	cancel := a.api.OnLinkState(func(ev LinkStateEvent) {
		mu.Lock()
		defer mu.Unlock()
		states = append(states, ev.State)
	})
	defer cancel()
	a.start()

	eventually(t, "the status says no-entry", func() bool { return a.api.GetNetworkStats().State == "no-entry" })
	eventually(t, "the window was told", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.Contains(states, "no-entry")
	})

	a.api.v2l.Lock()
	s := a.api.v2s
	a.api.v2l.Unlock()
	require.False(t, s.entry().hasRoute())
	_, err := s.boot.AddCustom("noise3://192.0.2.50:4430?mask=" + "0202020202020202020202020202020202020202020202020202020202020202")
	require.NoError(t, err)
	require.True(t, s.entry().hasRoute())
}
