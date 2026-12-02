package app_test

import (
	"context"
	"testing"
	"time"
)

// A member who goes silent without a leave is not counted in a call after the term of the call's
// liveness: the count of the call agrees with the list of the room, which already leaves them out.
func TestASilentMemberIsNotCountedInACallAfterItsTerm(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	c, err := alice.app.StartGroupCall(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	sendCallWire(t, w, bob, carol, callJSON("alive", id, "", c.CallID, c.Coordinator))
	w.drain()
	if got, _ := carol.app.ActiveGroupCall(id, ""); len(got.Members) != 2 {
		t.Fatalf("before the silence: %v, want alice and bob", got.Members)
	}
	// bob goes silent with no leave; alice keeps the call alive while bob's term runs out
	w.clk.off.Add(int64(100 * time.Second))
	if err := alice.app.KeepGroupCallAlive(ctx, id, "", c.CallID, c.Coordinator); err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.clk.off.Add(int64(60 * time.Second)) // bob has been silent for 160 s; the call was kept 60 s ago
	w.drain()
	got, ok := carol.app.ActiveGroupCall(id, "")
	if !ok {
		t.Fatal("the call ended")
	}
	if len(got.Members) != 1 || got.Members[0] != alice.nodeHex() {
		t.Fatalf("a silent member is still counted: %v", got.Members)
	}
}
