package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// A name that was published and then erased: the record cannot be empty, so it is replaced by one that says
// what a list shows for a member without a name, and the permit follows the setting at once.
func TestAnErasedNameBecomesTheShortIDAndTheWithdrawnPermitStopsCounting(t *testing.T) {
	w, ns, id := team(t, 3)
	bob, carol := ns[1], ns[2]
	ctx := context.Background()
	node := carol.nodeHex()
	short := node[:4] + "…" + node[len(node)-4:]
	if err := carol.app.SetOwnProfile(ctx, "Вера", profileJPEG); err != nil {
		t.Fatal(err)
	}
	w.published()
	w.clk.off.Add(int64(11 * time.Minute))
	if err := carol.app.SetAllowContactFromSpaces(ctx, true); err != nil {
		t.Fatal(err)
	}
	w.published()
	if m := memberNamed(t, bob, id, node); m.Name != "Вера" || !m.CanAddContact {
		t.Fatalf("before: name %q, may be added %v", m.Name, m.CanAddContact)
	}

	// the name is erased (the window still hands the picture) and the setting turned off right after it, inside
	// the ten minutes of the last record
	if err := carol.app.SetOwnProfile(ctx, "", profileJPEG); err != nil {
		t.Fatal(err)
	}
	if err := carol.app.SetAllowContactFromSpaces(ctx, false); err != nil {
		t.Fatal(err)
	}
	w.drain()
	m := memberNamed(t, bob, id, node)
	if m.CanAddContact {
		t.Error("the member may still be added after the permit was taken back")
	}
	if m.Name != short || len(m.Avatar) != 0 {
		t.Errorf("after: name %q with %d bytes of picture, want %q and none", m.Name, len(m.Avatar), short)
	}
	if err := bob.app.AddContactFromSpace(id, node); !errors.Is(err, app.ErrNoPermit) {
		t.Errorf("adding after the withdrawal: %v, want ErrNoPermit", err)
	}

	// the start hands the empty name again: nothing more is written, so a new name is not held back
	w.clk.off.Add(int64(11 * time.Minute))
	if err := carol.app.SetOwnProfile(ctx, "", profileJPEG); err != nil {
		t.Fatal(err)
	}
	if err := carol.app.SetOwnProfile(ctx, "Вера", nil); err != nil {
		t.Fatal(err)
	}
	w.published()
	if got := memberNamed(t, bob, id, node).Name; got != "Вера" {
		t.Errorf("the name set after a repeated empty one: %q", got)
	}
}
