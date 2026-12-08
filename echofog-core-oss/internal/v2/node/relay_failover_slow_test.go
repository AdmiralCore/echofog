package node_test

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// A relay that turns slow in the middle of a call, with answers after 0.8 s, is not taken for dead:
// nothing is noted and no other circuit is asked.
func TestSlowRelayInACallIsNotTakenForDead(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("takes real seconds")
	}
	w := newTwoRelays(t, nil)
	from := w.caller.id.DeviceID
	w.callee.rt.SetCallAdmit(func(d [32]byte) bool { return d == [32]byte(from) })
	var count atomic.Int64
	w.callee.rt.CallTransport().RegisterFastFrameHandler(transport.MediaAudio, func([]byte, types.PeerID) error {
		count.Add(1)
		return nil
	})
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				_ = w.caller.rt.CallTransport().SendUnreliableFrame(types.PeerID(w.callee.id.DeviceID), transport.MediaAudio, make([]byte, 1000))
			}
		}
	}()
	waitFor(t, 10*time.Second, "media through a relay", func() bool { return count.Load() > 100 })
	used := w.usedRelay(t)
	for _, p := range w.lines[used] {
		p.SetDelay(200 * time.Millisecond) // two lines each way: 0.8 s there and back
	}
	time.Sleep(6 * time.Second)
	before := count.Load()
	waitFor(t, 3*time.Second, "media still coming through the slow relay", func() bool { return count.Load() > before+20 })
	if n := w.caller.rt.DeadRelaysForTest(); n != 0 {
		t.Errorf("the slow relay was noted as dead (%d)", n)
	}
	if n := w.relays[1-used].rt.RelayConnectsForTest(); n != 0 {
		t.Errorf("%d circuits asked of the other relay", n)
	}
}
