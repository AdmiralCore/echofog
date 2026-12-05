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
	// incomingWait is how long a circuit over maxIncomingCircuits waits for a handshake place. The
	// relay gives up on it sooner, at its refusal deadline of 1 to 4 s (services.md §6.3).
	incomingWait = 5 * time.Second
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
	wait := time.NewTimer(incomingWait)
	defer wait.Stop()
	select {
	case c.sem <- struct{}{}:
		return true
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
