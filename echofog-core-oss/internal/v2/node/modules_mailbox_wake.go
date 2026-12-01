package node

import (
	"context"
	"time"
)

// WakeMailbox ends the pause of the mailbox fetch loop, so that it looks at the queues now. A phone
// calls for it when something the pause did not foresee changed: the network came back
// (NetworkChanged does it itself, through wakeWaiting), the app came to the foreground
// (SetBackground does it itself). A suspended node still fetches nothing.
func (r *Runtime) WakeMailbox() {
	select {
	case r.mailWake <- struct{}{}:
	default: // a wake is already waiting
	}
}

// FetchMailbox looks at the node's queues once and returns when that is done, for a caller that has
// to know it: a scheduled job of a phone. It waits for a fetch of the loop that is under way, and in
// foreground it long-polls as the loop does. A node that keeps no queue has nothing to fetch.
func (r *Runtime) FetchMailbox(ctx context.Context) error {
	if !r.running() {
		return ErrClosed
	}
	if r.Background() == BackgroundSuspended {
		return ErrBackground
	}
	r.mu.Lock()
	recv := r.mailRecv
	r.mu.Unlock()
	if recv == nil {
		return nil
	}
	return recv.Tick(ctx)
}

// fetchPause is the pause of the fetch loop before its next turn. Out of the foreground it is long:
// a limited node looks rarely, and a suspended one fetches nothing, so it need not wake until
// WakeMailbox says that something changed.
func fetchPause(prev time.Duration, failed bool, bg Background) time.Duration {
	return nextFetchPause(prev, failed, bg != BackgroundForeground)
}
