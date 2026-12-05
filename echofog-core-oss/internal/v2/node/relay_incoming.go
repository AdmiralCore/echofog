package node

import (
	"context"
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/v2/relay"
)

// Why a circuit a relay asked this node to take was not answered.
const (
	droppedBusy      = iota // no handshake place within incomingWait
	droppedDeclined         // this node does not answer that rendezvous ID or caller now
	droppedFailed           // the answer could not be given to the relay
	droppedNotARelay        // it came over a session that is not with a relay of ours
	incomingDropReasons
)

var (
	// incomingWait is how long a circuit over maxIncomingCircuits waits for a handshake place. A
	// relay gives up on its target after 1 to 4 s from the CONNECT (services.md §6.3), and the target
	// is not told which: the wait stays under the shortest of that, with room for the way here, so
	// that a circuit nobody waits for any more is out of the queue and not answered into nothing.
	incomingWait = 900 * time.Millisecond
	// incomingDropsEvery is how often a node writes which circuits it did not answer.
	incomingDropsEvery = time.Minute
)

// takePlace takes a handshake place for an incoming circuit, waiting up to incomingWait for one.
func (c *relayClient) takePlace(ctx context.Context) bool {
	select {
	case c.sem <- struct{}{}:
		return true
	default:
	}
	limit, start := incomingWait, time.Now()
	wait := time.NewTimer(limit)
	defer wait.Stop()
	select {
	case c.sem <- struct{}{}:
		// a place and the end of the wait may come together: the end of the wait counts
		if time.Since(start) < limit {
			return true
		}
		<-c.sem
	case <-wait.C:
	case <-ctx.Done():
	}
	return false
}

// countUnanswered counts a circuit that ended in its answer; a node that is closing counts none.
func (c *relayClient) countUnanswered(ctx context.Context, err error) {
	if err == nil || ctx.Err() != nil {
		return
	}
	var refused *relay.RefusedError
	if errors.As(err, &refused) {
		c.dropped[droppedDeclined].Add(1)
		return
	}
	c.dropped[droppedFailed].Add(1)
}

// logIncomingDrops writes once every incomingDropsEvery how many circuits asked of this node were
// not answered, when there were any. The line names no peer.
func (r *Runtime) logIncomingDrops() {
	if r.log == nil {
		return
	}
	every := incomingDropsEvery
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-r.ctx.Done():
				return
			case <-tick.C:
			}
			var n [incomingDropReasons]uint64
			var all uint64
			for i := range n {
				n[i] = r.relayc.dropped[i].Swap(0)
				all += n[i]
			}
			if all > 0 {
				r.log.Info("relay: incoming dropped", "busy", n[droppedBusy], "declined", n[droppedDeclined],
					"failed", n[droppedFailed], "not_a_relay", n[droppedNotARelay])
			}
		}
	}()
}
