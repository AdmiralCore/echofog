package app_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// A lost device holds the copy of the account it was linked with, and with it a way into every space. Once it is
// revoked that way is shut: nobody enters by it and reads what is written afterwards.
func TestARevokedDeviceCannotEnterTheSpacesWithTheInvitationsOfItsCopy(t *testing.T) {
	w, ns := newGroupWorld(t, 3)
	alice, bob, thief := ns[0], ns[1], ns[2]
	ctx := context.Background()
	g, err := alice.app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()

	raw, err := alice.app.AccountCopyPlain(ctx) // what the lost device was given
	if err != nil {
		t.Fatal(err)
	}
	var copied struct {
		Spaces []app.AccountSpace `json:"spaces"`
	}
	if err := json.Unmarshal(raw, &copied); err != nil || len(copied.Spaces) != 1 || copied.Spaces[0].Invite == "" {
		t.Fatalf("the copy: %+v, %v", copied, err)
	}
	w.drain()

	if n, err := alice.app.DeviceRevoked(ctx); err != nil || n != 1 {
		t.Fatalf("DeviceRevoked ended %d invitations, %v; want 1", n, err)
	}
	_, _ = thief.app.JoinGroup(ctx, copied.Spaces[0].Invite) // a refusal may be silent
	w.drain()
	if _, err := alice.app.ChatSend(ctx, gref(g.ID, ""), app.SendReq{Text: "после отзыва"}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if got := len(memberRoles(t, alice, g.ID)); got != 2 {
		t.Fatalf("%d members, want 2: the copy still opens the space", got)
	}
	if page, err := thief.app.ChatHistory(ctx, gref(g.ID, ""), "", 20); err == nil && len(page.Messages) != 0 {
		t.Fatalf("the holder of the copy reads %+v", page.Messages)
	}
	if page, err := bob.app.ChatHistory(ctx, gref(g.ID, ""), "", 20); err != nil || len(page.Messages) != 1 {
		t.Fatalf("a member: %+v, %v", page, err)
	}
}

// The invitations of the copies of another account are not this account's to end, and one of them in a space does not
// stop the calling back of the own ones.
func TestOnlyTheOwnInvitationsOfCopiesAreCalledBack(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if _, err := alice.app.AccountCopyPlain(ctx); err != nil {
		t.Fatal(err)
	}
	w.drain()
	var alices string
	for _, i := range accountInvitesOf(t, alice, id) {
		if i.Link != "" {
			alices = i.Nonce
		}
	}
	own, err := bob.app.CreateGroup(ctx, "Своя", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bob.app.AccountCopyPlain(ctx); err != nil {
		t.Fatal(err)
	}
	w.drain()
	mine := 0 // bob's own: one in his space and one he made in alice's
	for _, g := range []string{id, own.ID} {
		for _, i := range accountInvitesOf(t, bob, g) {
			if i.Link != "" {
				mine++
			}
		}
	}
	n, err := bob.app.RevokeAccountInvites(ctx)
	if err != nil || n != mine || mine != 2 || alices == "" {
		t.Fatalf("revoked %d, %v; bob made %d", n, err, mine)
	}
	w.drain()
	for _, i := range accountInvitesOf(t, alice, id) {
		if i.Nonce == alices && i.Revoked {
			t.Fatal("an invitation of another account was ended")
		}
	}
}
