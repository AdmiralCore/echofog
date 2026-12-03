package app_test

import (
	"context"
	"testing"
	"time"
)

// A node can say until when its own account may not write in a group: nothing before a timeout, its
// end while it runs, nothing again once it is lifted.
func TestGroupTimeoutUntilIsTheEndOfMyOwnTimeout(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	until := func(n *gNode) int64 {
		u, err := n.app.GroupTimeoutUntil(id)
		if err != nil {
			t.Fatalf("until: %v", err)
		}
		return u
	}
	if u := until(bob); u != 0 {
		t.Fatalf("no timeout yet, got %d", u)
	}
	if err := alice.app.GroupTimeout(ctx, id, bob.nodeHex(), 10); err != nil {
		t.Fatalf("timeout: %v", err)
	}
	w.drain()
	left := time.Unix(until(bob), 0).Sub(w.clk.Now())
	if left < 9*time.Minute || left > 10*time.Minute {
		t.Fatalf("the timeout of 10 minutes ends in %v", left)
	}
	if u := until(alice); u != 0 {
		t.Fatalf("the moderator is in no timeout, got %d", u)
	}
	if err := alice.app.GroupTimeout(ctx, id, bob.nodeHex(), 0); err != nil {
		t.Fatalf("lift: %v", err)
	}
	w.drain()
	if u := until(bob); u != 0 {
		t.Fatalf("lifted, got %d", u)
	}
}
