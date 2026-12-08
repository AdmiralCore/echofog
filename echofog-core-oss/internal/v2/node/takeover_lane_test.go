package node_test

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/node"
)

// 1052: the lane of a takeover is above the last one given out and above the highest one the journals hold, and never
// the first one, which the lost device wrote under.
func TestATakeoverTakesALaneNobodyWroteIn(t *testing.T) {
	for _, c := range []struct{ journals, want uint32 }{{0, 2}, {7, 8}} {
		w := newRevokeWorld(t)
		e := w.another(node.RestoredKey)
		if !e.rt.CanTakeOver() || w.b.rt.CanTakeOver() || w.a.rt.CanTakeOver() {
			t.Fatalf("may take over: restored %v, copy %v, primary %v", e.rt.CanTakeOver(), w.b.rt.CanTakeOver(), w.a.rt.CanTakeOver())
		}
		if err := e.rt.ResetDevicesAbove(c.journals); err != nil {
			t.Fatal(err)
		}
		if got := e.rt.DeviceRole(); !got.Primary || got.Lane != c.want {
			t.Fatalf("journals up to %d: %+v, want lane %d", c.journals, got, c.want)
		}
	}
}
