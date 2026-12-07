package node_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/chat"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// NET-SWITCH-1: the phone changes its network (Wi-Fi to mobile) in the middle of a batch of
// letters. The carrier of the old address goes silent while letters are on it; the platform then
// reports the change and the node binds a new carrier. Everything that was sent arrives, none
// twice, and within netSwitchWithin of the change: sooner than any resend after a missing receipt.
const netSwitchWithin = 3 * time.Second

func TestAddressChangeInTheMiddleOfABatchLosesAndDoublesNothing(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	got := map[string]int{}
	var lastNew time.Time // when the last letter that had not come before came
	var order []string    // the letters as they first came
	hear := chat.Events{Message: func(in chat.Incoming) error {
		mu.Lock()
		defer mu.Unlock()
		if got[in.Message.Text] == 0 {
			lastNew = time.Now()
			order = append(order, in.Message.Text)
		}
		got[in.Message.Text]++
		return nil
	}}
	heard := func() int { mu.Lock(); defer mu.Unlock(); return len(got) }
	withChat := func(c *node.Config) {
		pathFeatures(c)
		c.Chat = true
		c.ChatEvents = hear
	}

	queue := newCarrierQueue()
	b := newTestNodeWith(t, cards.Visible, true, []carrier.Listener{queue}, nil, withChat)
	a := newTestNodeWith(t, cards.Hidden, false, nil, nil, withChat)
	b.start(t)
	a.start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()

	old := memcarrier.NewQUIC()
	queue.push(old.Server)
	if _, _, err := a.rt.Session(ctx, b.id.DeviceID, node.DialOpt{Card: b.peerCard(t), Carrier: old.Client}); err != nil {
		t.Fatalf("Session: %v", err)
	}
	waitPaths(t, b.rt, a.id.DeviceID, []uint64{0})
	if err := a.rt.IngestPeerCard(ownCard(t, b, objects.ScopePeer)); err != nil {
		t.Fatal(err)
	}
	if err := b.rt.IngestPeerCard(ownCard(t, a, objects.ScopePeer)); err != nil {
		t.Fatal(err)
	}

	const before, onTheDeadPath, after = 10, 10, 10
	const total = before + onTheDeadPath + after
	text := func(i int) string { return fmt.Sprintf("пачка-%02d", i) }
	send := func(from, to int) {
		for i := from; i < to; i++ {
			sayTo(t, a, b, text(i))
		}
	}
	send(0, before)
	waitUntil(t, 5*time.Second, "the letters before the change", func() bool { return heard() >= before })

	old.SetLatency(time.Hour) // the old address is gone: what is written to it never arrives
	t.Cleanup(old.Drop)
	send(before, before+onTheDeadPath)
	time.Sleep(200 * time.Millisecond)
	if n := heard(); n != before {
		t.Fatalf("%d letters came over the carrier that is gone", n-before)
	}

	fresh := memcarrier.NewQUIC()
	queue.push(fresh.Server)
	changed := time.Now()
	if err := a.rt.NetworkChanged(ctx, node.DialOpt{Carrier: fresh.Client}); err != nil {
		t.Fatalf("NetworkChanged: %v", err)
	}
	send(before+onTheDeadPath, total)

	waitUntil(t, netSwitchWithin, "the whole batch after the change", func() bool { return heard() == total })
	mu.Lock()
	took := lastNew.Sub(changed)
	mu.Unlock()
	if took > netSwitchWithin {
		t.Fatalf("the last letter came %v after the change, want at most %v", took, netSwitchWithin)
	}
	t.Logf("the whole batch %v after the change", took)
	time.Sleep(time.Second) // a late double would show now
	mu.Lock()
	defer mu.Unlock()
	// what waited for the dead path goes first: the pause drawn after a return, which spreads the calls of many
	// nodes, is not for a peer whose session has moved, and letters written later must not overtake it. The first
	// of them was on its way at the change and may come either side.
	came := map[string]int{}
	for at, s := range order {
		came[s] = at
	}
	for i := before + 1; i < before+onTheDeadPath; i++ {
		if came[text(i)] > came[text(before+onTheDeadPath)] {
			t.Errorf("letter %d, written on the dead path, came after letters written after the change", i)
		}
	}
	for i := 0; i < total; i++ {
		if n := got[text(i)]; n != 1 {
			t.Errorf("letter %d came %d times", i, n)
		}
	}
}
