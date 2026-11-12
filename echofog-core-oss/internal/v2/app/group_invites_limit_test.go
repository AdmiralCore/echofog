package app_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// maxInvitesOfOneMaker is the ceiling of the task: the invitations of one maker in a group that
// still let people in. A panel that keeps making them runs into it instead of growing the log.
const maxInvitesOfOneMaker = 20

func TestOneMakerStopsAtTwentyActiveInvitations(t *testing.T) {
	_, ns := newGroupWorld(t, 1)
	alice := ns[0]
	ctx := context.Background()
	g, err := alice.app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	for i := 0; i < maxInvitesOfOneMaker; i++ {
		if _, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour}); err != nil {
			t.Fatalf("invitation %d: %v", i+1, err)
		}
	}
	if _, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour}); !errors.Is(err, app.ErrTooManyInvites) {
		t.Fatalf("the %d-st invitation: %v", maxInvitesOfOneMaker+1, err)
	}

	// a revoked one no longer lets anybody in, so it does not count
	list, err := alice.app.GroupInvites(g.ID)
	if err != nil || len(list) != maxInvitesOfOneMaker {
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
	for i := 0; i < maxInvitesOfOneMaker; i++ {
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
