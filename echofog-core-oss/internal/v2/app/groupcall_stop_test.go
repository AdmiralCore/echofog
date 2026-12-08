package app_test

import (
	"context"
	"testing"
)

// A node that stops is not a member that left quietly: the call it started is over for everybody,
// or it is out of a call another node started (CALLS-STOP-1).
func TestEndCallsClosesTheCallTheNodeOwns(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	c, err := alice.app.StartGroupCall(ctx, id)
	if err != nil {
		t.Fatalf("StartGroupCall: %v", err)
	}
	w.drain()
	for _, n := range []*gNode{bob, carol} {
		if err := n.app.KeepGroupCallAlive(ctx, id, "", c.CallID, c.Coordinator); err != nil {
			t.Fatalf("KeepGroupCallAlive: %v", err)
		}
	}
	w.drain()

	evB, stop := callEvents(bob)
	defer stop()
	alice.app.EndCalls(ctx)
	w.drain()

	if end := evB.of("callend"); len(end) != 1 || end[0].CallID != c.CallID || end[0].Group != id {
		t.Fatalf("the others were not told the call is over: %+v", evB.got)
	}
	if _, ok := bob.app.ActiveGroupCall(id, ""); ok {
		t.Fatal("the call of a stopped node is still active for the others")
	}
	if _, ok := alice.app.ActiveGroupCall(id, ""); ok {
		t.Fatal("the stopped node keeps its own call")
	}
}

// The other way round: a node that joined a call and stops says it left, and the owner's call goes
// on without it.
func TestEndCallsLeavesTheCallOfAnother(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c, err := alice.app.StartGroupCall(ctx, id)
	if err != nil {
		t.Fatalf("StartGroupCall: %v", err)
	}
	w.drain()
	if err := bob.app.KeepGroupCallAlive(ctx, id, "", c.CallID, c.Coordinator); err != nil {
		t.Fatalf("KeepGroupCallAlive: %v", err)
	}
	w.drain()

	evA, stop := callEvents(alice)
	defer stop()
	bob.app.EndCalls(ctx)
	w.drain()

	if end := evA.of("callend"); len(end) != 0 {
		t.Fatalf("a member that stops ended somebody else's call: %+v", evA.got)
	}
	got, ok := alice.app.ActiveGroupCall(id, "")
	if !ok || got.CallID != c.CallID {
		t.Fatalf("the owner's call is not the one that goes on: %+v, %v", got, ok)
	}
	for _, m := range got.Members {
		if m == bob.nodeHex() {
			t.Fatalf("a stopped member is still in the call: %v", got.Members)
		}
	}
}
