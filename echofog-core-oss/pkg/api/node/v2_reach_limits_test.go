package node

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A contact link is posted for many people: ten clients without a listener open the same one, one
// after the other, while those before them stay connected. Every one gets in and what it writes
// arrives.
func TestV2ReachContactLinkTenInARow(t *testing.T) {
	const people = 10
	entry := newV2Entry(t)
	a := newV2Client(t, "many-a")
	a.start()
	joinEntry(t, a, entry)

	var link string
	require.Eventually(t, func() bool {
		st, err := a.api.GetAccessStatus()
		link = st.Link
		return err == nil && link != ""
	}, 10*time.Second, 100*time.Millisecond, "the contact link")

	for i := 1; i <= people; i++ {
		b := newV2Client(t, fmt.Sprintf("many-b%d", i))
		b.start()
		joinEntry(t, b, entry)
		started := time.Now()
		var joinErr error
		for end := time.Now().Add(30 * time.Second); ; time.Sleep(time.Second) {
			if _, joinErr = b.api.JoinInvite(link); joinErr == nil || time.Now().After(end) {
				break
			}
		}
		require.NoErrorf(t, joinErr, "person %d of %d opens the link", i, people)
		text := fmt.Sprintf("пишет человек %d", i)
		v2SendAndSee(t, b, a, text)
		t.Logf("person %d: in and heard after %s", i, time.Since(started).Round(time.Millisecond))
	}
}
