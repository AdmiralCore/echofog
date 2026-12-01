package node

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Several people open the link of a space at the same moment: the history each one is handed may
// not hold the joins of the others yet, and theirs may reach the author before its own does. In the
// end everybody sees everybody all the same.
func TestV2ReachSpaceLinkNewcomersAtOnce(t *testing.T) {
	const newcomers, rounds = 4, 3
	entry := newV2Entry(t)
	owner := newV2Client(t, "once-owner")
	owner.start()
	joinEntry(t, owner, entry)

	var people []*v2Peer
	for i := 1; i <= newcomers; i++ {
		p := newV2Client(t, fmt.Sprintf("once-%d", i))
		p.start()
		joinEntry(t, p, entry)
		people = append(people, p)
	}
	all := append([]*v2Peer{owner}, people...)

	for round := 1; round <= rounds; round++ {
		g, err := owner.api.CreateGroup(fmt.Sprintf("Все разом %d", round), "", "private")
		require.NoError(t, err)
		link := v2InviteLink(t, owner, g.ID, false)

		var wg sync.WaitGroup
		errs := make([]error, len(people))
		for i, p := range people {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = p.api.JoinGroup(link)
			}()
		}
		wg.Wait()
		for i, err := range errs {
			require.NoErrorf(t, err, "round %d: newcomer %d opens the link", round, i+1)
		}

		started := time.Now()
		var behind []string
		ok := false
		for end := time.Now().Add(45 * time.Second); !ok && time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
			behind = behind[:0]
			for i, p := range all {
				if n := v2Members(p, g.ID); n != len(all) {
					behind = append(behind, fmt.Sprintf("%d sees %d", i, n))
				}
			}
			ok = len(behind) == 0
		}
		require.Truef(t, ok, "round %d: not everybody sees all %d members: %v", round, len(all), behind)
		t.Logf("round %d: everybody sees all %d members after %s", round, len(all), time.Since(started).Round(time.Second))
	}
}
