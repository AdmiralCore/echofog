package node_test

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// The relay goes silent in a call: the call's signals move to the new path with the media, both ways, and
// none sent during the move is lost. A signal gap of seconds makes the other side take a new coordinator.
func TestCallSignalsMoveWithTheMediaWhenTheRelayGoesSilent(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("takes real seconds")
	}
	w := newTwoRelays(t, nil)
	ends := []*reachClient{w.caller, w.callee}
	type end struct {
		mu   sync.Mutex
		last time.Time
		gap  time.Duration
		got  int
		sent atomic.Int64
	}
	var at [2]end
	for i, c := range ends {
		from := ends[1-i].id.DeviceID
		c.rt.SetCallAdmit(func(d [32]byte) bool { return d == [32]byte(from) })
		e := &at[i]
		c.rt.CallTransport().RegisterFastFrameHandler(transport.Signal, func([]byte, types.PeerID) error {
			e.mu.Lock()
			defer e.mu.Unlock()
			now := time.Now()
			if !e.last.IsZero() {
				e.gap = max(e.gap, now.Sub(e.last))
			}
			e.last, e.got = now, e.got+1
			return nil
		})
	}
	got := func(i int) int { at[i].mu.Lock(); defer at[i].mu.Unlock(); return at[i].got }
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i, c := range ends {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tick := time.NewTicker(200 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-stop:
					return
				case <-tick.C:
					// media keeps the path in use, as in a call; the signal goes beside it
					_ = c.rt.CallTransport().SendUnreliableFrame(types.PeerID(ends[1-i].id.DeviceID), transport.MediaAudio, make([]byte, 200))
					if node.SendCallPingForTest(c.rt, ends[1-i].id.DeviceID) == nil {
						at[1-i].sent.Add(1)
					}
				}
			}
		}()
	}
	waitFor(t, 15*time.Second, "signals both ways", func() bool { return got(0) > 10 && got(1) > 10 })

	for _, p := range w.lines[w.usedRelay(t)] {
		p.SetLatency(time.Hour)
	}
	time.Sleep(9 * time.Second) // past the time the old path is dropped
	close(stop)
	wg.Wait()
	time.Sleep(time.Second)
	for i := range at {
		at[i].mu.Lock()
		gap, n := at[i].gap, at[i].got
		at[i].mu.Unlock()
		sent := int(at[i].sent.Load())
		t.Logf("end %d: %d of %d signals, longest gap %v", i, n, sent, gap)
		if gap > 3*time.Second {
			t.Errorf("end %d: no signals for %v, want at most 3 s", i, gap)
		}
		if n < sent {
			t.Errorf("end %d: %d of %d signals lost", i, sent-n, sent)
		}
	}
}
