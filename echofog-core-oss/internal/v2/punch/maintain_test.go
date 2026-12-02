package punch

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/frame"
)

// A punched path dies. The engine does not remember its success for ever: it punches again, no more
// often than it offers anyway (DIR-4).
func TestEnginePunchesAgainAfterTheDirectPathDies(t *testing.T) {
	r := newRig(t, Initiator)
	pair := memcarrier.NewQUIC()
	r.net.result = pair.Client
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = r.eng.Maintain(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	nonce := offerNonce(t, r)
	r.eng.HandleControl(offerFrame(nonce, "203.0.113.5:61000"))
	advanceUntil(t, r.clk, 10*time.Millisecond, 500, func() bool { return len(r.bound) > 0 })
	r.mu.Lock()
	r.direct = true // the path is there
	r.mu.Unlock()
	for i := 0; i < 400; i++ {
		r.clk.Advance(time.Second)
		time.Sleep(time.Millisecond)
	}
	if n := len(r.link.frames(frame.TypePunchOffer)); n != 1 {
		t.Fatalf("%d offers while the direct path is there, want 1", n)
	}
	select {
	case <-done:
		t.Fatal("the engine stopped after the bind")
	default:
	}

	r.mu.Lock()
	r.direct = false // and now it is not
	r.mu.Unlock()
	advanceUntil(t, r.clk, time.Second, 300, func() bool { return len(r.link.frames(frame.TypePunchOffer)) >= 2 })
}
