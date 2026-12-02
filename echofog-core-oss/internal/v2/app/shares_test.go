package app_test

import (
	"context"
	"encoding/hex"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// Who may learn this node's address besides the contacts: the members of the spaces it is in, and
// nobody else (services.md §6.4).
func TestSharesSpace(t *testing.T) {
	w, ns := newGroupWorld(t, 3)
	alice, bob, stranger := ns[0], ns[1], ns[2]
	ctx := context.Background()
	if alice.app.SharesSpace(bob.node) {
		t.Fatal("no space yet")
	}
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
	if !alice.app.SharesSpace(bob.node) || !bob.app.SharesSpace(alice.node) {
		t.Fatal("two members of one space do not count as such")
	}
	if alice.app.SharesSpace(stranger.node) || stranger.app.SharesSpace(alice.node) {
		t.Fatal("somebody who is in no space of ours counts as a member")
	}
	if alice.app.SharesSpace([32]byte{1}) || alice.app.SharesSpace(alice.node) {
		t.Fatal("an unknown node, or this account itself, counts as a member")
	}
	if !alice.app.MayLearnAddress(bob.node) || alice.app.MayLearnAddress(stranger.node) {
		t.Fatal("a member of a shared space may learn the address, a stranger may not")
	}
	if err := alice.app.GroupRemove(ctx, g.ID, hex.EncodeToString(bob.node[:]), true); err != nil {
		t.Fatalf("ban: %v", err)
	}
	w.drain()
	if alice.app.SharesSpace(bob.node) {
		t.Fatal("a removed member still counts")
	}
}
