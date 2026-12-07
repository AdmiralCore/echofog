package node

import (
	"testing"
	"time"
)

// A suspended node fetches nothing: its loop must not wake every second for that. A change of state
// wakes it.
func TestFetchPauseOfASuspendedNodeIsLong(t *testing.T) {
	t.Parallel()
	for _, bg := range []Background{BackgroundSuspended, BackgroundLimited} {
		if got := fetchPause(time.Second, false, bg); got != mailboxLimitedPoll {
			t.Errorf("%s: %v, want %v", bg, got, mailboxLimitedPoll)
		}
	}
	if got := fetchPause(mailboxLimitedPoll, false, BackgroundForeground); got != time.Second {
		t.Errorf("foreground: %v", got)
	}
	if got := fetchPause(0, true, BackgroundForeground); got != 2*time.Second {
		t.Errorf("a first failure: %v", got)
	}
}
