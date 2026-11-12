package node

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// keeperAttempts reads the attempt counter of the running keeper.
func keeperAttempts(api *NodeApi) int {
	api.v2l.Lock()
	s := api.v2s
	api.v2l.Unlock()
	if s == nil || s.keep == nil {
		return 0
	}
	s.keep.mu.Lock()
	defer s.keep.mu.Unlock()
	return len(s.keep.attempts)
}

// TestKeeperRedialsWhenTheTableHoldsOnlyDeadSessions: after the peer is gone the table still lists
// the closed session until the sweep, but the keeper must count only live ones: it goes to
// connecting and dials instead of waiting up to a minute. The session is really in the table; the
// counter is the runtime's, not a fake one.
func TestKeeperRedialsWhenTheTableHoldsOnlyDeadSessions(t *testing.T) {
	a := newV2Peer(t, "ka")
	b := newV2Peer(t, "kb")
	a.other, b.other = b, a
	a.start()
	b.start()
	aSeesB, _ := befriend(t, a, b)

	_, err := a.api.ChatSend(ChatRef{Kind: "dm", ID: aSeesB}, SendRequest{Text: "до обрыва"})
	require.NoError(t, err)

	a.api.v2l.Lock()
	rt := a.api.v2s.rt
	a.api.v2l.Unlock()
	eventually(t, "a holds a live session", func() bool {
		return rt.LiveCount() > 0 && len(rt.Status().Sessions) > 0
	})
	before := keeperAttempts(a.api)

	b.api.StopNode()

	deadtabled := false
	require.Eventually(t, func() bool {
		st := rt.Status()
		live := rt.LiveCount()
		if live == 0 && len(st.Sessions) > 0 {
			deadtabled = true
			return true
		}
		return false
	}, 20*time.Second, 20*time.Millisecond, "the closed session left the table instead of staying until the sweep")
	require.True(t, deadtabled)

	require.Eventually(t, func() bool {
		return keeperAttempts(a.api) > before && a.api.v2LinkState().State != v2LinkConnected
	}, 15*time.Second, 50*time.Millisecond,
		"the keeper counted a dead session as live and did not redial")
}
