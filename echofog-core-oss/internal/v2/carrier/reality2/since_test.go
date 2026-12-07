package reality2

import (
	"testing"
	"time"
)

// A filter read back from the store may miss what was taken just before the restart, so a hello stamped before
// this start gets no answer from the node: it goes to the cover like any stranger's.
func TestGateRefusesAHelloStampedBeforeTheStart(t *testing.T) {
	clk := newTestClock(time.Unix(1793664000, 0))
	replay := NewReplay(ReplayConfig{KV: newMemKV(), Now: clk.Now})
	conn, cover := newFakeConn(), &fakeCover{}
	g, mask := newTestGate(t, conn, cover, replay, 0, clk)

	old := tokenHello(t, mask, testAddr, clk.Now().Add(-30*time.Second))
	startPump(t, g)
	for _, p := range initialFlight(t, old) {
		conn.in <- fakePacket{p, fakeAddr("198.51.100.8:4444")}
	}
	waitCount(t, cover, 2)

	v, err := NewVerifier([]MaskKey{{Private: mask}}, []string{testAddr}, replay, clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	for stamp, want := range map[time.Duration]bool{-time.Second: false, 0: true, 5 * time.Second: true} {
		hello, err := ParseHello(tokenHello(t, mask, testAddr, clk.Now().Add(stamp)))
		if err != nil {
			t.Fatal(err)
		}
		if got := v.Verify(hello); got != want {
			t.Errorf("hello stamped %v after the start: admitted %v, want %v", stamp, got, want)
		}
	}
}
