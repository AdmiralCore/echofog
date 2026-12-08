package app_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// A group file without a password: the empty password is the flag of the format, the key is the
// group's own key (its genesis digest), and anyone who has the file opens it.
func TestGroupSnapshotWithoutPassword(t *testing.T) {
	w, ns := newGroupWorld(t, 4)
	alice, bob, carol, dave := ns[0], ns[1], ns[2], ns[3]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	inv, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	send(t, alice, gref(g.ID, ""), "без пароля")
	w.drain()

	path := filepath.Join(t.TempDir(), "team.fogzip")
	if err := alice.app.GroupSnapshotExport(ctx, g.ID, path, ""); err != nil {
		t.Fatalf("export without a password: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(raw), "FOGZIP3\n") {
		t.Fatalf("the file of no password is another version: %v %q", err, raw[:min(8, len(raw))])
	}
	if strings.Contains(string(raw), "без пароля") {
		t.Fatal("the history is not sealed")
	}
	// the newcomer opens it with nothing typed
	info, n, err := carol.app.GroupSnapshotImport(ctx, path, "")
	if err != nil {
		t.Fatalf("import without a password: %v", err)
	}
	if info.ID != g.ID || info.Title != "Команда" || n == 0 {
		t.Fatalf("imported %+v, %d events", info, n)
	}
	page, err := carol.app.ChatHistory(ctx, gref(g.ID, ""), "", 20)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].Text != "без пароля" {
		t.Fatalf("the history: %+v, %v", page.Messages, err)
	}
	// a password typed out of habit is not needed: the file itself says it has none
	if _, _, err := dave.app.GroupSnapshotImport(ctx, path, "ignored"); err != nil {
		t.Fatalf("a password on a file without one: %v", err)
	}
}

// A password of one character is a password: there is no length or complexity rule, and the file
// with it is still the file of the old version, which older builds read as before.
func TestGroupSnapshotAnyPassword(t *testing.T) {
	w, ns := newGroupWorld(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	send(t, alice, gref(g.ID, ""), "с паролем")
	w.drain()

	path := filepath.Join(t.TempDir(), "team.fogzip")
	if err := alice.app.GroupSnapshotExport(ctx, g.ID, path, "x"); err != nil {
		t.Fatalf("a one-character password: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(raw), "FOGZIP2\n") {
		t.Fatalf("a file with a password keeps its version: %v %q", err, raw[:min(8, len(raw))])
	}
	if _, n, err := bob.app.GroupSnapshotImport(ctx, path, "x"); err != nil || n == 0 {
		t.Fatalf("import with the same password: %d, %v", n, err)
	}
	if _, _, err := carol.app.GroupSnapshotImport(ctx, path, "y"); !errors.Is(err, app.ErrSnapshotFile) {
		t.Fatalf("a wrong password: %v", err)
	}
}
