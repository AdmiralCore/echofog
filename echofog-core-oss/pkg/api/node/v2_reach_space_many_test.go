package node

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// One link of a space is posted for many people: ten newcomers without a listener join by it, one
// after the other, while those before them stay connected. Every one gets in, sees the history and
// the author sees it; at the end everybody sees everybody. Then the nodes stop one by one, each
// within its bound, whoever has left before it.
func TestV2ReachSpaceLinkTenNewcomers(t *testing.T) {
	const newcomers = 10
	entry := newV2Entry(t)
	owner := newV2Client(t, "ten-owner")
	owner.start()
	joinEntry(t, owner, entry)
	g, err := owner.api.CreateGroup("Одна ссылка на всех", "", "private")
	require.NoError(t, err)
	_, err = owner.api.SendGroupMessage(g.ID, "до прихода новых")
	require.NoError(t, err)
	link := v2InviteLink(t, owner, g.ID, false)

	// A newcomer has no time of its own to get in: under -race on a loaded machine one takes several times longer.
	// The bound is that of the run (-timeout), less a minute to say which one stayed out.
	joinBound := 5 * time.Minute
	if end, ok := t.Deadline(); ok {
		joinBound = time.Until(end) - time.Minute
	}
	runs := time.Now().Add(joinBound)

	all := []*v2Peer{owner}
	for i := 1; i <= newcomers; i++ {
		p := newV2Client(t, fmt.Sprintf("ten-%d", i))
		p.start()
		joinEntry(t, p, entry)
		started := time.Now()
		_, err := p.api.JoinGroup(link)
		require.NoErrorf(t, err, "newcomer %d of %d opens the link", i, newcomers)
		require.Eventuallyf(t, func() bool {
			return v2Members(p, g.ID) >= i+1 && v2Members(owner, g.ID) == i+1 &&
				v2HasMessage(p, ChatRef{Kind: "group", ID: g.ID}, "до прихода новых")
		}, time.Until(runs), 100*time.Millisecond, "newcomer %d of %d is in, sees the members and the history", i, newcomers)
		t.Logf("newcomer %d: in after %s", i, time.Since(started).Round(time.Millisecond))
		all = append(all, p)
	}

	started := time.Now()
	var behind []string
	ok := false
	for end := time.Now().Add(3 * time.Minute); !ok && time.Now().Before(end); time.Sleep(time.Second) {
		behind = behind[:0]
		for i, p := range all {
			if n := v2Members(p, g.ID); n != newcomers+1 {
				behind = append(behind, fmt.Sprintf("%d sees %d", i, n))
			}
		}
		ok = len(behind) == 0
	}
	require.Truef(t, ok, "not everybody sees all %d members: %v", newcomers+1, behind)
	t.Logf("everybody sees all %d members %s after the last one came in", newcomers+1, time.Since(started).Round(time.Second))

	var stops []string
	var longest time.Duration
	for _, p := range all {
		over := stacksOfASlowStop(t)
		began := time.Now()
		p.api.StopNode()
		took := time.Since(began)
		over()
		stops, longest = append(stops, took.Round(10*time.Millisecond).String()), max(longest, took)
	}
	t.Logf("stops, the author first: %s", strings.Join(stops, " "))
	require.LessOrEqual(t, longest, stopBound, "no stop waits for those who have left")
}
