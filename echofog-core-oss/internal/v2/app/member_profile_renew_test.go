package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// The second name a member sets within ten minutes is held; once the ten minutes are over, the last value is
// published and every member of the space sees it (member-profile.md §2).
func TestTheLastNameOfTwoChangesWithinAMinuteReachesEveryoneAfterTheWindow(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := alice.app.SetOwnProfile(ctx, "Аня", nil); err != nil {
		t.Fatal(err)
	}
	w.published()
	w.clk.off.Add(int64(time.Minute))
	if err := alice.app.SetOwnProfile(ctx, "Анна", nil); err != nil {
		t.Fatal(err)
	}
	w.published()
	if m := memberNamed(t, bob, id, alice.nodeHex()); m.Name != "Аня" {
		t.Fatalf("within the window bob sees %q, want Аня", m.Name)
	}
	w.clk.off.Add(int64(10 * time.Minute))
	alice.app.MaintainProfiles(ctx)
	w.drain()
	if m := memberNamed(t, bob, id, alice.nodeHex()); m.Name != "Анна" {
		t.Fatalf("after the window bob sees %q, want the last value Анна", m.Name)
	}
}

// A permit that ends within two days is renewed by its author while it is still a member: a contact request
// after the old permit's end is still taken without asking.
func TestAPermitWithTwoDaysLeftIsRenewed(t *testing.T) {
	w, ns, id := team(t, 3)
	bob, carol := ns[1], ns[2]
	ctx := context.Background()
	carol.befriend(t, bob)
	if err := carol.app.SetAllowContactFromSpaces(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := carol.app.SetOwnProfile(ctx, "Вера", nil); err != nil {
		t.Fatal(err)
	}
	w.published()
	w.clk.off.Add(int64(6*24*time.Hour + 12*time.Hour))
	carol.app.MaintainProfiles(ctx)
	w.drain()
	w.clk.off.Add(int64(36 * time.Hour))
	if err := bob.app.AddContactFromSpace(id, carol.nodeHex()); err != nil {
		t.Fatalf("after the old permit's end, with a renewed one: %v", err)
	}
}

// Creating a group publishes the creator's name in it.
func TestCreatingAGroupPublishesTheOwnName(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice := ns[0]
	ctx := context.Background()
	if err := alice.app.SetOwnProfile(ctx, "Аня", nil); err != nil {
		t.Fatal(err)
	}
	g, err := alice.app.CreateGroup(ctx, "Новая", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	w.published()
	if m := memberNamed(t, alice, g.ID, alice.nodeHex()); m.Name != "Аня" {
		t.Fatalf("the creator's own list names it %q, want Аня", m.Name)
	}
}
