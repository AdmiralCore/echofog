package node

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A stop closes the store last, which writes out what it holds in memory: on a loaded disk that takes seconds, and
// the store gives itself 10 s. Both bounds watch for a hang and are no goal of speed. stopBound is for the whole stop,
// nodeStopBound for everything before the store is
// closed, whoever is away and whatever waits for them: there a wait for those who have left would show.
const (
	stopBound     = 16 * time.Second
	nodeStopBound = 6 * time.Second
)

// stopWithinBounds stops the node of p, checks both bounds and says how long the whole stop took.
func stopWithinBounds(t *testing.T, p *v2Peer) time.Duration {
	t.Helper()
	over := stacksOfASlowStop(t)
	began := time.Now()
	p.api.StopNode()
	took := time.Since(began)
	over()
	before := took - p.api.v2storeClose
	assert.LessOrEqual(t, took, stopBound, "the whole stop")
	assert.LessOrEqualf(t, before, nodeStopBound, "the stop before the store is closed (%s in all, %s of it the store) waits for somebody", took, p.api.v2storeClose)
	return took
}

// stacksOfASlowStop writes down, when the stop under way has taken longer than nodeStopBound, who is stopping and who
// is at the chat keys or the store: a stop that runs long is rare and comes only on a loaded machine. The caller
// calls the returned function when the stop is over.
func stacksOfASlowStop(t *testing.T) (over func()) {
	done, wrote := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(wrote)
		select {
		case <-done:
			return
		case <-time.After(nodeStopBound):
		}
		buf := make([]byte, 32<<20)
		var keep []string
		for _, g := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
			for _, of := range []string{".Stop(", ".stop", ".Close(", "chat/crypto", "internal/v2/store"} {
				if strings.Contains(g, of) {
					keep = append(keep, g)
					break
				}
			}
		}
		t.Logf("a stop is slow:\n%s", strings.Join(keep, "\n\n"))
	}()
	return func() { close(done); <-wrote }
}

// The members of a space go away, words for them wait in the outbox and a pass is calling them
// through the entry node. The stop of the author does not wait for that pass.
func TestV2ReachStopWithMembersAway(t *testing.T) {
	const newcomers = 4
	entry := newV2Entry(t)
	owner := newV2Client(t, "away-owner")
	owner.start()
	joinEntry(t, owner, entry)
	g, err := owner.api.CreateGroup("Все ушли", "", "private")
	require.NoError(t, err)
	link := v2InviteLink(t, owner, g.ID, false)

	var people []*v2Peer
	var pubs []string
	for i := 1; i <= newcomers; i++ {
		p := newV2Client(t, fmt.Sprintf("away-%d", i))
		p.start()
		joinEntry(t, p, entry)
		_, err := p.api.JoinGroup(link)
		require.NoErrorf(t, err, "newcomer %d opens the link", i)
		require.Eventuallyf(t, func() bool { return v2Members(owner, g.ID) == i+1 },
			60*time.Second, 100*time.Millisecond, "newcomer %d is in", i)
		v2ReachContacts(t, owner, p)
		people = append(people, p)
		pubs = append(pubs, p.wantNode())
	}

	for _, p := range people {
		p.api.StopNode()
	}
	for _, pub := range pubs {
		_, err := owner.api.ChatSend(ChatRef{Kind: "dm", ID: pub}, SendRequest{Text: "кто здесь?"})
		require.NoError(t, err)
	}
	time.Sleep(3 * time.Second) // the outbox goes every two seconds: a pass is under way

	// the stop does not wait for a pass that calls those who are away
	took := stopWithinBounds(t, owner)
	t.Logf("StopNode of the author took %s, %s of it the store", took.Round(time.Millisecond), owner.api.v2storeClose.Round(time.Millisecond))
}
