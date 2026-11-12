package app_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

func TestOneMakerStopsAtTwentyActiveInvitations(t *testing.T) {
	_, ns := newGroupWorld(t, 1)
	alice := ns[0]
	ctx := context.Background()
	g, err := alice.app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	for i := 0; i < app.MaxActiveInvites; i++ {
		if _, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour}); err != nil {
			t.Fatalf("invitation %d: %v", i+1, err)
		}
	}
	if _, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour}); !errors.Is(err, app.ErrTooManyInvites) {
		t.Fatalf("the %d-st invitation: %v", app.MaxActiveInvites+1, err)
	}

	// a revoked one no longer lets anybody in, so it does not count
	list, err := alice.app.GroupInvites(g.ID)
	if err != nil || len(list) != app.MaxActiveInvites {
		t.Fatalf("invitations: %d, %v", len(list), err)
	}
	if err := alice.app.GroupInviteRevoke(ctx, g.ID, list[0].Nonce); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour}); err != nil {
		t.Fatalf("room after a revocation: %v", err)
	}
}

func TestExpiredInvitationsDoNotCountAgainstTheCeiling(t *testing.T) {
	w, ns := newGroupWorld(t, 1)
	alice := ns[0]
	ctx := context.Background()
	g, err := alice.app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	for i := 0; i < app.MaxActiveInvites; i++ {
		if _, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour}); err != nil {
			t.Fatalf("invitation %d: %v", i+1, err)
		}
	}
	w.clk.off.Add(int64(2 * time.Hour)) // all twenty are over
	if _, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour}); err != nil {
		t.Fatalf("the place expired invitations leave: %v", err)
	}
}

// a loop that makes invitations leaves a marked line in the application log: five a minute is a
// healthy hand, the sixth is the sign of a panel asking for one on every event.
func TestInvitationsMadeTooOftenAreWarnedAbout(t *testing.T) {
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(old) })

	_, ns := newGroupWorld(t, 1)
	alice := ns[0]
	ctx := context.Background()
	g, err := alice.app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	for i := 0; i < 5; i++ {
		if _, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour}); err != nil {
			t.Fatalf("invitation %d: %v", i+1, err)
		}
	}
	if strings.Contains(log.String(), "level=WARN") {
		t.Fatalf("five a minute are not a loop yet: %s", log.String())
	}
	if _, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour}); err != nil {
		t.Fatalf("the sixth invitation: %v", err)
	}
	if !strings.Contains(log.String(), "level=WARN") || !strings.Contains(log.String(), "invitation") {
		t.Fatalf("the sixth invitation in a minute went unnoticed: %q", log.String())
	}
	if n := strings.Count(log.String(), "level=WARN"); n != 1 {
		t.Fatalf("warned %d times, want one: %s", n, log.String())
	}
}

// twenty active invitations are the ceiling of the panel, not of the group file: the file takes the
// quick link the group already has, and the ceiling does not grow.
func TestTheCeilingDoesNotStopTheGroupFile(t *testing.T) {
	_, ns := newGroupWorld(t, 1)
	alice := ns[0]
	ctx := context.Background()
	g, err := alice.app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	if _, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: app.QuickInviteTTL, Label: app.QuickInviteLabel}); err != nil {
		t.Fatalf("the quick link: %v", err)
	}
	for i := 1; i < app.MaxActiveInvites; i++ {
		if _, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour}); err != nil {
			t.Fatalf("invitation %d: %v", i+1, err)
		}
	}
	path := filepath.Join(t.TempDir(), "team.fogzip")
	if err := alice.app.GroupSnapshotExport(ctx, g.ID, path, "пароль123"); err != nil {
		t.Fatalf("the group file at the ceiling: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the group file: %v", err)
	}
	if list, err := alice.app.GroupInvites(g.ID); err != nil || len(list) != app.MaxActiveInvites {
		t.Fatalf("the export made another invitation: %d, %v", len(list), err)
	}
}

// without a quick link to take, the group file refuses at the ceiling in words, not with the
// generic refusal of the app.
func TestTheCeilingSpeaksOfItsNumber(t *testing.T) {
	_, ns := newGroupWorld(t, 1)
	alice := ns[0]
	ctx := context.Background()
	g, err := alice.app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	for i := 0; i < app.MaxActiveInvites; i++ {
		if _, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: 7 * 24 * time.Hour, Label: "snapshot"}); err != nil {
			t.Fatalf("invitation %d: %v", i+1, err)
		}
	}
	path := filepath.Join(t.TempDir(), "team.fogzip")
	err = alice.app.GroupSnapshotExport(ctx, g.ID, path, "пароль123")
	if !errors.Is(err, app.ErrTooManyInvites) {
		t.Fatalf("the group file without a quick link: %v", err)
	}
	got := app.UserMessage(err)
	if generic := app.UserMessage(errors.New("app: another refusal")); got == generic {
		t.Fatalf("the ceiling is explained by the generic text: %q", got)
	}
	if !strings.Contains(got, strconv.Itoa(app.MaxActiveInvites)) {
		t.Fatalf("the refusal does not name the ceiling: %q", got)
	}
}

// The quick link of a group is the invitation made with the terms of v1's quick one: the note
// "quick", the default role, no limit, no approval and a day or more left. Anything else under the
// same note is somebody's own invitation, not the quick link.
func TestTheQuickLinkIsOnlyTheOneMadeWithItsOwnTerms(t *testing.T) {
	cases := []struct {
		name   string
		spec   app.InviteSpec
		revoke bool
		want   bool
	}{
		{"the quick one", app.InviteSpec{TTL: app.QuickInviteTTL, Label: app.QuickInviteLabel}, false, true},
		{"a revoked one", app.InviteSpec{TTL: app.QuickInviteTTL, Label: app.QuickInviteLabel}, true, false},
		{"another note", app.InviteSpec{TTL: app.QuickInviteTTL, Label: "team"}, false, false},
		{"a role", app.InviteSpec{TTL: app.QuickInviteTTL, Label: app.QuickInviteLabel, Role: "member"}, false, false},
		{"a limit", app.InviteSpec{TTL: app.QuickInviteTTL, Label: app.QuickInviteLabel, Uses: 5}, false, false},
		{"an approval", app.InviteSpec{TTL: app.QuickInviteTTL, Label: app.QuickInviteLabel, Approval: true}, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, ns := newGroupWorld(t, 1)
			alice := ns[0]
			ctx := context.Background()
			g, err := alice.app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
			if err != nil {
				t.Fatalf("CreateGroup: %v", err)
			}
			inv, err := alice.app.GroupInviteCreate(ctx, g.ID, tc.spec)
			if err != nil {
				t.Fatalf("GroupInviteCreate: %v", err)
			}
			if tc.revoke {
				if err := alice.app.GroupInviteRevoke(ctx, g.ID, inv.Nonce); err != nil {
					t.Fatalf("GroupInviteRevoke: %v", err)
				}
			}
			link, ok, err := alice.app.GroupQuickLink(g.ID)
			if err != nil {
				t.Fatalf("GroupQuickLink: %v", err)
			}
			if ok != tc.want {
				t.Fatalf("the quick link: %v, want %v", ok, tc.want)
			}
			if ok && link != inv.Link {
				t.Fatalf("the quick link: %q, want %q", link, inv.Link)
			}
		})
	}
}

// the quick link belongs to its maker: the invitation of another member, even with the same note,
// is not this node's quick link.
func TestTheQuickLinkOfSomebodyElseIsNotReused(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	inv, err := bob.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: app.QuickInviteTTL, Label: app.QuickInviteLabel})
	if err != nil {
		t.Fatalf("GroupInviteCreate: %v", err)
	}
	w.drain()
	if _, ok, err := alice.app.GroupQuickLink(id); err != nil || ok {
		t.Fatalf("somebody else's quick link is not this node's: %v, %v", ok, err)
	}
	if link, ok, err := bob.app.GroupQuickLink(id); err != nil || !ok || link != inv.Link {
		t.Fatalf("its maker's own quick link: %q, %v, %v", link, ok, err)
	}
}

// the quick link is renewed a day before its end: the app clock, not the wall clock, decides.
func TestTheQuickLinkNeedsADayLeft(t *testing.T) {
	w, ns := newGroupWorld(t, 1)
	alice := ns[0]
	ctx := context.Background()
	g, err := alice.app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	inv, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: app.QuickInviteTTL, Label: app.QuickInviteLabel})
	if err != nil {
		t.Fatalf("GroupInviteCreate: %v", err)
	}
	w.clk.off.Add(int64(app.QuickInviteTTL - app.QuickInviteRenew)) // exactly a day is left
	if link, ok, err := alice.app.GroupQuickLink(g.ID); err != nil || !ok || link != inv.Link {
		t.Fatalf("a day left still makes it the quick link: %q, %v, %v", link, ok, err)
	}
	w.clk.off.Add(int64(time.Hour)) // less than a day is left
	if _, ok, err := alice.app.GroupQuickLink(g.ID); err != nil || ok {
		t.Fatalf("less than a day left: the next quick link takes over: %v, %v", ok, err)
	}
}
