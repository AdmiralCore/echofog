package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// A new role comes from the window with no id: the core mints one, as the protocol-1 backend does,
// and the role is there with its title, rank and permissions, and it can be changed by that id.
func TestNewRoleGetsItsIDFromTheCore(t *testing.T) {
	_, ns, id := team(t, 2)
	alice := ns[0]
	ctx := context.Background()
	r, err := alice.app.GroupRoleSave(ctx, id, app.GroupRole{Title: "Модератор", Color: 0x336699, Rank: 5, Perms: 1})
	if err != nil {
		t.Fatalf("a new role without an id: %v", err)
	}
	if r.ID == "" {
		t.Fatal("the core gave the new role no id")
	}
	roles, err := alice.app.GroupRoles(id)
	if err != nil {
		t.Fatal(err)
	}
	var got *app.GroupRole
	for i := range roles {
		if roles[i].ID == r.ID {
			got = &roles[i]
		}
	}
	if got == nil || got.Title != "Модератор" || got.Rank != 5 || got.Perms != 1 {
		t.Fatalf("the role is not there as it was made: %+v in %+v", got, roles)
	}
	again, err := alice.app.GroupRoleSave(ctx, id, app.GroupRole{ID: r.ID, Title: "Модератор 2", Rank: 5, Perms: 3})
	if err != nil || again.Title != "Модератор 2" || again.Perms != 3 {
		t.Fatalf("the role cannot be changed by the id it got: %+v, %v", again, err)
	}
}

// The refusals say what is wrong: a role talks about the role, a sound about the sound, and a
// transfer in the wrong state says so in words, not in the error's English.
func TestRoleSoundAndTransferErrorsSayTheirCause(t *testing.T) {
	generic := app.UserMessage(app.ErrRequest)
	for word, err := range map[string]error{"роль": app.ErrRoleRequest, "звук": app.ErrSoundRequest} {
		msg := app.UserMessage(err)
		if msg == "" || msg == generic || !strings.Contains(strings.ToLower(msg), word) || strings.Contains(msg, "сроки") {
			t.Fatalf("the %q refusal reads %q", word, msg)
		}
	}
	if msg := app.UserMessage(app.ErrBadState); msg == "" || strings.Contains(msg, "state") {
		t.Fatalf("a transfer in the wrong state reads %q", msg)
	}
}
