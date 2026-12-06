package convsync

import (
	"bytes"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// 1033 (accept): a round that runs while the owner is still being told of a waiting letter must not tell of the end
// of the wait first, or the message stays "waiting" for ever.
func TestTheEndOfAWaitIsNotToldBeforeItsBeginning(t *testing.T) {
	w := newMailWorld(t, 2)
	w.needCard = true
	w.cardKnown = map[[32]byte]bool{}
	node, hs := bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{17}, 32)
	w.setReach(1, node, hs, nil)

	var mu sync.Mutex
	var order []string
	note := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }
	ended := make(chan struct{})
	round := make(chan struct{})
	e := w.ms[0].eng
	e.cfg.Waits = func([32]byte, string) {
		w.cardKnown[[32]byte(node)] = true // the card comes at this very moment
		go func() { e.retryParked(); close(round) }()
		select {
		case <-ended:
		case <-time.After(300 * time.Millisecond):
		}
		note("began")
	}
	e.cfg.Waited = func([32]byte, string, bool) { note("ended"); close(ended) }
	w.publish(0, convlog.Draft{Kind: 200, Body: []byte{1}})
	w.deliver()
	select {
	case <-round:
	case <-time.After(5 * time.Second):
		t.Fatal("the round did not finish")
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(order, []string{"began", "ended"}) {
		t.Fatalf("the owner was told %v, want the beginning before the end", order)
	}
}
