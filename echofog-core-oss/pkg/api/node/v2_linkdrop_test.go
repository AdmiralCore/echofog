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
	joined, _ := s.entry().DialCards(ctx)
	require.Equal(t, 1, joined, "without a manual entry the card of the node is dialed")

	st, err := b.api.GetAccessStatus()
	require.NoError(t, err)
	_, err = s.boot.AddCustom(st.Link)
	require.NoError(t, err)

	joined, _ = s.entry().DialCards(ctx)
	require.Zero(t, joined, "the card of a manual entry node was dialed outside the entry list")
	joined, _ = s.entry().DialEntries(ctx)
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
	joined, class := s.entry().DialEntries(ctx)
	require.Equal(t, 1, joined, "the card of the entry node is the last try")
	require.Empty(t, class)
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
		e, err := s.entry().CheckedEntry(line)
		require.NoError(t, err)
		require.Equal(t, want, e.Listed, line)
	}
	_, err = s.entry().CheckedEntry("not an entry")
	require.Error(t, err)
	// a line that came with a link keeps its mark: the check gives it no exemption of a user's own
	linked := "noise3://192.0.2.62:4430?mask=" + mask + "&device=" + strings.Repeat("0a", 32)
	_, added, err := s.boot.AddFromLink(linked)
	require.NoError(t, err)
	require.True(t, added)
	e, err := s.entry().CheckedEntry(linked)
	require.NoError(t, err)
	require.True(t, e.FromLink, "the mark of a link is lost on a check")
	require.False(t, e.Listed)
	require.True(t, s.keep.DialsInRuns(), "the keeper of a running stack dials in runs")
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
	require.False(t, s.entry().HasRoute())
	_, err := s.boot.AddCustom("noise3://192.0.2.50:4430?mask=" + "0202020202020202020202020202020202020202020202020202020202020202")
	require.NoError(t, err)
	require.True(t, s.entry().HasRoute())
}
