package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// ---- MSG-FUN-2b: sixteen unconfirmed pixels, taking back an author's pixels ----------------------------------------

func TestTheSeventeenthUnconfirmedPixelIsRefusedAndAModeratorFreesTheAuthor(t *testing.T) {
	w, ns, id := wallTeam(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	for i := 0; i < 16; i++ {
		w.clk.off.Add(int64(61 * time.Second))
		if err := bob.app.PixelPlace(ctx, id, i%16, i/16, 1+i%15); err != nil {
			t.Fatalf("pixel %d: %v", i, err)
		}
	}
	w.drain()
	wall, _ := bob.app.PixelWall(id)
	if wall.Unconfirmed != 16 || wall.MaxUnconfirmed != 16 {
		t.Fatalf("the screen is told %d of %d", wall.Unconfirmed, wall.MaxUnconfirmed)
	}
	w.clk.off.Add(int64(61 * time.Second))
	if err := bob.app.PixelPlace(ctx, id, 5, 5, 5); !errors.Is(err, app.ErrPixelUnconfirmed) {
		t.Fatalf("the seventeenth: %v", err)
	}
	if err := bob.app.PixelClear(ctx, id, bob.nodeHex()); !errors.Is(err, app.ErrNoRight) {
		t.Fatalf("a member takes their own pixels back: %v", err)
	}
	if w, _ := alice.app.PixelWall(id); !w.CanClear {
		t.Fatal("the owner may not take pixels back")
	}
	if err := alice.app.PixelClear(ctx, id, bob.nodeHex()); err != nil {
		t.Fatalf("PixelClear: %v", err)
	}
	w.drain()
	got, _ := bob.app.PixelWall(id)
	if got.Counted != 0 || got.Unconfirmed != 0 {
		t.Fatalf("after the clear: %+v", got)
	}
	log, err := alice.app.GroupModerationLog(id)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range log {
		if e.Action == "pixel-clear" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no pixel-clear in the moderation log: %+v", log)
	}
	if err := alice.app.PixelClear(ctx, id, "ffff"); !errors.Is(err, app.ErrPixelBad) {
		t.Fatalf("a node that is not in the group: %v", err)
	}
	w.clk.off.Add(int64(61 * time.Second))
	if err := bob.app.PixelPlace(ctx, id, 5, 5, 5); err != nil {
		t.Fatalf("after the clear: %v", err)
	}
}

// ---- the return of MSG-FUN-2b: the pause of §9.3 in the app, the author who was removed, the rights of the screen ---------

// openTeam is team with an open space instead of a private one
func openTeam(t *testing.T, n int) (*gWorld, []*gNode, string) {
	t.Helper()
	w, ns := newGroupWorld(t, n)
	ctx := context.Background()
	g, err := ns[0].app.CreateGroup(ctx, "Площадь", "открытое пространство", app.GroupOpen)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	for _, m := range ns[1:] {
		inv, err := ns[0].app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
		if err != nil {
			t.Fatalf("GroupInviteCreate: %v", err)
		}
		if _, err := m.app.JoinGroup(ctx, inv.Link); err != nil {
			t.Fatalf("JoinGroup: %v", err)
		}
		w.drain()
	}
	return w, ns, g.ID
}

func TestTheWallOfALargeOpenSpaceWaitsForAModeratorAndWakesWhenOneComes(t *testing.T) {
	w, ns, id := openTeam(t, 3)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := alice.app.PixelSetup(ctx, id, true, 16, 16, 60); err != nil {
		t.Fatalf("PixelSetup: %v", err)
	}
	w.drain()
	if got, _ := bob.app.PixelWall(id); got.NeedsModerator || !got.CanPlace {
		t.Fatalf("a small open space is held to nothing: %+v", got)
	}
	defer app.SetPixelOpenLimit(2)() // three members are "a large space" now
	for name, n := range map[string]*gNode{"alice": alice, "bob": bob} {
		got, err := n.app.PixelWall(id)
		if err != nil {
			t.Fatal(err)
		}
		if !got.NeedsModerator {
			t.Fatalf("%s: the wall is not paused", name)
		}
		if got.CanPlace || got.CanSetup {
			t.Fatalf("%s: a paused wall takes pixels (%v) or settings (%v)", name, got.CanPlace, got.CanSetup)
		}
	}
	if err := bob.app.PixelPlace(ctx, id, 1, 1, 1); !errors.Is(err, app.ErrPixelNeedsModerator) {
		t.Fatalf("a pixel on a paused wall: %v", err)
	}
	if err := alice.app.PixelSetup(ctx, id, true, 32, 32, 60); !errors.Is(err, app.ErrPixelNeedsModerator) {
		t.Fatalf("switching the paused wall on: %v", err)
	}
	// switching it off is allowed
	if err := alice.app.PixelSetup(ctx, id, false, 16, 16, 60); err != nil {
		t.Fatalf("switching the paused wall off: %v", err)
	}
	// a moderator comes: the pause is over for everyone
	if err := alice.app.GroupSetRole(ctx, id, bob.nodeHex(), "moderator"); err != nil {
		t.Fatal(err)
	}
	w.drain()
	for name, n := range map[string]*gNode{"alice": alice, "bob": bob} {
		if got, _ := n.app.PixelWall(id); got.NeedsModerator {
			t.Fatalf("%s: still paused with a moderator in the space", name)
		}
	}
	if err := alice.app.PixelSetup(ctx, id, true, 16, 16, 60); err != nil {
		t.Fatalf("switching on with a moderator: %v", err)
	}
	w.drain()
	if err := bob.app.PixelPlace(ctx, id, 1, 1, 1); err != nil {
		t.Fatalf("a pixel with a moderator: %v", err)
	}
	// what the screen may offer: the moderator may take pixels back but does not manage the channels
	wall, _ := bob.app.PixelWall(id)
	if !wall.CanClear || wall.CanSetup {
		t.Fatalf("a moderator: CanClear %v, CanSetup %v (want true, false)", wall.CanClear, wall.CanSetup)
	}
	if wall, _ := alice.app.PixelWall(id); !wall.CanClear || !wall.CanSetup {
		t.Fatalf("the owner: CanClear %v, CanSetup %v", wall.CanClear, wall.CanSetup)
	}
}

func TestAClosedGroupTakesNoPixelClear(t *testing.T) {
	w, ns, id := wallTeam(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := bob.app.PixelPlace(ctx, id, 1, 1, 1); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := alice.app.GroupClose(ctx, id); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := alice.app.PixelClear(ctx, id, bob.nodeHex()); !errors.Is(err, app.ErrGroupClosed) {
		t.Fatalf("PixelClear in an archive: %v", err)
	}
	if got, _ := alice.app.PixelWall(id); got.Counted != 1 || got.CanClear {
		t.Fatalf("the archive: counted %d, CanClear %v", got.Counted, got.CanClear)
	}
}

// the pixels of an author stay in the log after the author is removed or banned: a moderator can still take them back
func TestPixelsOfAnAuthorWhoWasRemovedOrBannedCanStillBeTakenBack(t *testing.T) {
	for _, ban := range []bool{true, false} {
		w, ns, id := wallTeam(t, 3)
		alice, bob := ns[0], ns[1]
		ctx := context.Background()
		if err := bob.app.PixelPlace(ctx, id, 4, 4, 4); err != nil {
			t.Fatal(err)
		}
		w.drain()
		if got, _ := alice.app.PixelWall(id); got.Counted != 1 {
			t.Fatalf("setup: counted %d", got.Counted)
		}
		if err := alice.app.GroupRemove(ctx, id, bob.nodeHex(), ban); err != nil {
			t.Fatalf("GroupRemove(ban=%v): %v", ban, err)
		}
		w.drain()
		if err := alice.app.PixelClear(ctx, id, bob.nodeHex()); err != nil {
			t.Fatalf("PixelClear of a removed author (ban=%v): %v", ban, err)
		}
		w.drain()
		if got, _ := alice.app.PixelWall(id); got.Counted != 0 {
			t.Fatalf("ban=%v: the pixels of the removed author are still there: %d", ban, got.Counted)
		}
	}
}
