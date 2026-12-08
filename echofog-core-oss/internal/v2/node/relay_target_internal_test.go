package node

import (
	"testing"
	"time"
)

// A node that restored its account has two sessions with the relay for a while: the live one of its
// new device and the one of the old device, which has no path any more and is only kept until it is
// swept. A rendezvous CONNECT reaches the account, so the relay invites whichever session it finds
// first; the one without a path never answers (RESTORED-FLAKE-1).
func TestTheRelayInvitesTheSessionThatHasAPath(t *testing.T) {
	t.Parallel()
	at := time.Unix(1_800_000_000, 0)
	stale := inviteCandidate{id: 1, path: false, active: at.Add(time.Minute)} // even when it was the latest to be active
	live := inviteCandidate{id: 2, path: true, active: at}
	older := inviteCandidate{id: 3, path: true, active: at.Add(-time.Minute)}
	orders := [][]inviteCandidate{
		{stale, live}, {live, stale},
		{stale, older, live}, {older, stale, live}, {live, stale, older},
		{stale, live, older}, {older, live, stale}, {live, older, stale},
	}
	for _, cands := range orders {
		i := pickInvite(cands)
		if i < 0 || cands[i].id != 2 {
			t.Fatalf("picked %d of %v, want the live session with the latest activity (2)", i, cands)
		}
	}
	if i := pickInvite([]inviteCandidate{stale}); i != 0 {
		t.Fatalf("a node whose only session has no path: %d, want that one (the call may still revive it)", i)
	}
	if i := pickInvite(nil); i != -1 {
		t.Fatalf("no session: %d", i)
	}
}
