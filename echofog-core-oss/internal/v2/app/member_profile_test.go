package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// memberNamed returns the member of the space whose node is node, as the list shows it.
func memberNamed(t *testing.T, n *gNode, id, node string) app.GroupMember {
	t.Helper()
	ms, err := n.app.GroupMembers(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if m.Node == node {
			return m
		}
	}
	t.Fatalf("no member %s in the list", node)
	return app.GroupMember{}
}

// A member's name, set on the account, reaches the others in the space's list.
func TestTheProfileOfAMemberReachesTheListOfTheSpace(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := alice.app.SetOwnProfile(ctx, "Аня", nil); err != nil {
		t.Fatalf("set the name: %v", err)
	}
	w.published()
	if m := memberNamed(t, bob, id, alice.nodeHex()); m.Name != "Аня" {
		t.Fatalf("bob's list names alice %q, want Аня", m.Name)
	}
}

// A second change of the name within ten minutes is not taken by the others (member-profile.md §2): they
// keep the first one until the ten minutes pass.
func TestASecondNameWithinTenMinutesWaits(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := alice.app.SetOwnProfile(ctx, "Аня", nil); err != nil {
		t.Fatal(err)
	}
	w.published()
	if err := alice.app.SetOwnProfile(ctx, "Анна", nil); err != nil {
		t.Fatal(err)
	}
	w.published()
	if m := memberNamed(t, bob, id, alice.nodeHex()); m.Name != "Аня" {
		t.Fatalf("bob's list names alice %q within ten minutes of the first record, want Аня", m.Name)
	}
}

// An empty name publishes nothing; a name the record does not take is refused.
func TestAnEmptyNameIsNotPublishedAndABadNameIsRefused(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := alice.app.SetOwnProfile(ctx, "", nil); err != nil {
		t.Fatalf("an empty name: %v", err)
	}
	w.published()
	if m := memberNamed(t, bob, id, alice.nodeHex()); m.Name != "" {
		t.Fatalf("an empty name was published as %q", m.Name)
	}
	long := "очень длинное имя, которое не влезает в шестьдесят четыре знака вовсе точно"
	if err := alice.app.SetOwnProfile(ctx, long, nil); !errors.Is(err, app.ErrBadProfile) {
		t.Fatalf("a bad name: %v, want ErrBadProfile", err)
	}
}

// A member who allowed it lets anybody of a shared space write to them: the request is accepted without asking.
func TestAContactRequestWithAPermitFromASharedSpaceIsAcceptedWithoutAsking(t *testing.T) {
	w, ns, _ := team(t, 3)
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
	if _, err := carol.app.ChatSend(ctx, dmRef(bob), app.SendReq{Text: "здравствуйте"}); err != nil {
		t.Fatalf("carol writes: %v", err)
	}
	w.drain()
	if _, err := bob.app.Contacts(); err != nil {
		t.Fatal(err)
	}
	reqs, _ := bob.app.Requests()
	for _, r := range reqs {
		if r.Ref.ID == carol.nodeHex() {
			t.Fatalf("carol's request waits for bob's answer though a permit from a shared space is valid")
		}
	}
}

// The permit ends: after its end the request waits for the person as an ordinary one.
func TestAnExpiredPermitGivesNoAutoAccept(t *testing.T) {
	w, ns, _ := team(t, 3)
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
	w.clk.off.Add(int64(8 * 24 * time.Hour))
	if _, err := carol.app.ChatSend(ctx, dmRef(bob), app.SendReq{Text: "после срока"}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	reqs, _ := bob.app.Requests()
	found := false
	for _, r := range reqs {
		found = found || r.Ref.ID == carol.nodeHex()
	}
	if !found {
		t.Fatal("an expired permit auto-accepted carol")
	}
}

// Turning the setting off stops the permit at once: the next request waits for the person.
func TestTurningTheSettingOffStopsTheAutoAccept(t *testing.T) {
	w, ns, _ := team(t, 3)
	bob, carol := ns[1], ns[2]
	ctx := context.Background()
	carol.befriend(t, bob)
	if err := carol.app.SetAllowContactFromSpaces(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := carol.app.SetOwnProfile(ctx, "Вера", nil); err != nil {
		t.Fatal(err)
	}
	if err := carol.app.SetAllowContactFromSpaces(ctx, false); err != nil {
		t.Fatal(err)
	}
	w.published()
	if _, err := carol.app.ChatSend(ctx, dmRef(bob), app.SendReq{Text: "после выключения"}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	reqs, _ := bob.app.Requests()
	found := false
	for _, r := range reqs {
		found = found || r.Ref.ID == carol.nodeHex()
	}
	if !found {
		t.Fatal("a turned-off permit still auto-accepted carol")
	}
}

// Adding a member as a contact from the space needs a valid permit of that member.
func TestAddContactFromSpaceNeedsAValidPermit(t *testing.T) {
	w, ns, id := team(t, 3)
	bob, carol := ns[1], ns[2]
	ctx := context.Background()
	if err := carol.app.SetAllowContactFromSpaces(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := carol.app.SetOwnProfile(ctx, "Вера", nil); err != nil {
		t.Fatal(err)
	}
	w.published()
	if err := bob.app.AddContactFromSpace(id, carol.nodeHex()); err != nil {
		t.Fatalf("with a valid permit: %v", err)
	}
	w.clk.off.Add(int64(8 * 24 * time.Hour))
	if err := bob.app.AddContactFromSpace(id, carol.nodeHex()); !errors.Is(err, app.ErrNoPermit) {
		t.Fatalf("with an expired permit: %v, want ErrNoPermit", err)
	}
}

// A member's own permit adds nobody: a contact with oneself would be a chat with oneself.
func TestAddContactFromSpaceRefusesOneself(t *testing.T) {
	w, ns, id := team(t, 3)
	carol := ns[2]
	ctx := context.Background()
	if err := carol.app.SetAllowContactFromSpaces(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := carol.app.SetOwnProfile(ctx, "Вера", nil); err != nil {
		t.Fatal(err)
	}
	w.published()
	if err := carol.app.AddContactFromSpace(id, carol.nodeHex()); !errors.Is(err, app.ErrSelf) {
		t.Fatalf("with a valid permit of one's own: %v, want ErrSelf", err)
	}
	w.clk.off.Add(int64(8 * 24 * time.Hour))
	if err := carol.app.AddContactFromSpace(id, carol.nodeHex()); !errors.Is(err, app.ErrSelf) {
		t.Fatalf("with an expired permit of one's own: %v, want ErrSelf", err)
	}
	list, err := carol.app.Contacts()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.Node == carol.nodeHex() {
			t.Fatalf("a contact with oneself: %+v", c)
		}
	}
}
