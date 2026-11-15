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
