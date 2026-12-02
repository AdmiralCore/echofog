package punch

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// The two ends count the 30 s between offers from different moments: the sender from sending, the
// answering end from receiving. A next offer that travels faster than the one before it would come
// too early and be dropped without a word, and the round after a dead path would be lost with it. So
// the initiator leaves room beyond the 30 s.
func TestOfferAfterADeadPathLeavesRoom(t *testing.T) {
	r := newRig(t, Initiator)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	r.mu.Lock()
	r.direct = false
	r.mu.Unlock()
	go func() { _ = r.eng.Run(ctx) }()
	nonce := offerNonce(t, r)
	r.eng.HandleControl(offerFrame(nonce)) // an empty answer: the round ends at once
	// a second Run, as Maintain starts one when a path has died
	go func() { _ = r.eng.Run(ctx) }()
	advanceUntil(t, r.clk, 500*time.Millisecond, 700, func() bool { return len(r.link.frames(frame.TypePunchOffer)) > 1 })
	o := r.link.frames(frame.TypePunchOffer)
	if gap := o[1].at.Sub(o[0].at); gap < OfferInterval+time.Second {
		t.Fatalf("gap %v", gap)
	}
}
