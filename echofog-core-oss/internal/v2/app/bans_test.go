package app_test

import (
	"context"
	"errors"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// The owner lifts a ban: the banned account is off the list of banned ones, and it may be added
// again. A member who may not ban cannot lift one.
func TestOwnerLiftsABanAndTheListHoldsIt(t *testing.T) {
	_, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	if err := alice.app.GroupRemove(ctx, id, bob.nodeHex(), true); err != nil {
		t.Fatalf("ban: %v", err)
	}
	list, err := alice.app.GroupBans(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Node != bob.nodeHex() {
		t.Fatalf("the ban list is %+v, want bob alone", list)
	}
	if err := carol.app.GroupUnban(ctx, id, bob.nodeHex()); !errors.Is(err, app.ErrNoRight) {
		t.Fatalf("a member lifted a ban: %v", err)
	}
	if err := alice.app.GroupUnban(ctx, id, bob.nodeHex()); err != nil {
		t.Fatalf("lift the ban: %v", err)
	}
	if list, _ := alice.app.GroupBans(id); len(list) != 0 {
		t.Fatalf("a lifted ban is still listed: %+v", list)
	}
	// Whether bob may join again is the log's rule (a join is refused while the ban stands); the
	// add-by-key call needs a contact first, so it is not a check of that and is not asserted here.
}
