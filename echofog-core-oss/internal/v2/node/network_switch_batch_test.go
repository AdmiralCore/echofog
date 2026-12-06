package node_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// NET-SWITCH-1: the phone changes its address (Wi-Fi to mobile) in the middle of a batch of
// letters. The client dials from a new socket, so the peer sees a new address. Everything that was
// sent arrives, none twice, and the last of it within netSwitchWithin of the change.
const netSwitchWithin = 3 * time.Second

func TestAddressChangeInTheMiddleOfABatchLosesAndDoublesNothing(t *testing.T) {
	p := newReturnPair(t)
	if err := p.session(20 * time.Second); err != nil {
		t.Fatalf("the first session: %v", err)
	}
	if err := p.a.rt.IngestPeerCard(ownCard(t, p.b, objects.ScopePeer)); err != nil {
		t.Fatal(err)
	}
	if err := p.b.rt.IngestPeerCard(ownCard(t, p.a, objects.ScopePeer)); err != nil {
		t.Fatal(err)
	}
	const total = 30
	text := func(i int) string { return fmt.Sprintf("пачка-%02d", i) }
	var changedAt time.Time
	for i := 0; i < total; i++ {
		if i == total/2 {
			changedAt = time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			// the platform reports the new network; the sockets of the old one go away
			_ = p.a.rt.NetworkChanged(ctx, node.DialOpt{})
			cancel()
		}
		p.say(t, text(i))
	}
	for i := 0; i < total; i++ {
		if _, ok := p.waitHeard(t, text(i), netSwitchWithin+5*time.Second); !ok {
			t.Fatalf("letter %d did not arrive", i)
		}
	}
	if d := time.Since(changedAt); d > netSwitchWithin+5*time.Second {
		t.Logf("the whole batch took %v", d)
	}
	last, _ := p.heard(text(total - 1))
	if took := last.Sub(changedAt); took > netSwitchWithin {
		t.Fatalf("the last letter came %v after the change, want at most %v", took, netSwitchWithin)
	}
	time.Sleep(time.Second) // a late double would show now
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := 0; i < total; i++ {
		if n := p.n[text(i)]; n != 1 {
			t.Errorf("letter %d came %d times", i, n)
		}
	}
}
