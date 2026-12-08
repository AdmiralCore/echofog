package node_test

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// The relay stops carrying without closing anything (its machine hangs, its network is cut): the
// call is back through the other relay within 3 s, and the silent relay is noted as dead.
func TestRelayGoesSilentInTheMiddleOfACall(t *testing.T) {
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
	if n := w.caller.rt.DeadRelaysForTest(); n != 0 {
		t.Fatalf("%d relays noted dead while the call is fine", n)
	}

	used := w.usedRelay(t)
	for _, p := range w.lines[used] {
		p.SetLatency(time.Hour) // nothing more arrives, and nothing is closed
	}
	t0 := time.Now()
	time.Sleep(200 * time.Millisecond) // what was in flight lands
	before := count.Load()
	waitFor(t, 15*time.Second, "media again through the other relay", func() bool { return count.Load() > before+20 })
	back := time.Since(t0)
	t.Logf("media back %v after the relay went silent", back)
	if back > 3*time.Second {
		t.Errorf("media back after %v, want at most 3 s", back)
	}
	if w.relays[1-used].rt.RelayConnectsForTest() == 0 {
		t.Error("the new circuit did not go through the other relay")
	}
	if n := w.caller.rt.DeadRelaysForTest(); n == 0 {
		t.Error("the silent relay was not noted as dead")
	}
}

// The relay that closes its lines is noted as dead too (the wiring of the penalty in the node).
func TestRelayThatClosesIsNotedDead(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("takes real seconds")
	}
	w := newTwoRelays(t, nil)
	used := w.usedRelay(t)
	for _, p := range w.lines[used] {
		_ = p.Server.Close()
	}
	waitFor(t, 10*time.Second, "the dead relay noted", func() bool { return w.caller.rt.DeadRelaysForTest() > 0 })
}
