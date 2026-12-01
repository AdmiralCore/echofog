package node

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// stopBound is how long a stop of a node may take, whoever is away and whatever waits for them.
const stopBound = 6 * time.Second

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

	started := time.Now()
	owner.api.StopNode()
	took := time.Since(started)
	t.Logf("StopNode of the author took %s", took.Round(time.Millisecond))
	require.LessOrEqual(t, took, stopBound, "the stop does not wait for a pass that calls those who are away")
}
