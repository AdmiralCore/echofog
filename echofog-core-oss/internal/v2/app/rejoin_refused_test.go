package app_test

import (
	"context"
	"testing"
	"time"
)

// A change the log refuses is not written and not sent. It must not stay in the membership history held
// in memory either: a later change of rights would give it effect here and nowhere else.
func TestARefusedChangeLeavesNoTrace(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	if err := bob.app.GroupRemove(ctx, id, carol.nodeHex(), false); err == nil {
		t.Fatal("a plain member removed another")
	}
	if err := alice.app.GroupSetRole(ctx, id, bob.nodeHex(), "admin"); err != nil {
		t.Fatal(err)
	}
	w.drain()
	for name, n := range map[string]*gNode{"alice": alice, "bob": bob, "carol": carol} {
		if got := len(memberRoles(t, n, id)); got != 3 {
			t.Errorf("%s lists %d members, want 3", name, got)
		}
	}
}
