package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

const lookJSON = `{"v":1,"name":"Ночь","look":{"theme":"night"}}`

func wantLook(t *testing.T, ns []*gNode, id, preset, when string) {
	t.Helper()
	for i, n := range ns {
		l, err := n.app.GroupLook(id)
		if err != nil {
			t.Fatalf("%s: node %d: %v", when, i, err)
		}
		if l.Preset != preset {
			t.Errorf("%s: node %d has %q, want %q", when, i, l.Preset, preset)
		}
	}
}

func TestGroupLookOfTheOwnerReachesEveryMemberAndTellsTheScreen(t *testing.T) {
	w, ns, id := team(t, 3)
	ev, stop := callEvents(ns[2])
	defer stop()
	wantLook(t, ns, id, "", "a new group")
	fid := strings.Repeat("ab", 16)
	if err := ns[0].app.SetGroupLook(context.Background(), id, lookJSON, fid); err != nil {
		t.Fatalf("the owner publishes: %v", err)
	}
	w.drain()
	wantLook(t, ns, id, lookJSON, "after the owner published")
	if l, _ := ns[2].app.GroupLook(id); l.Fid != fid || l.By == "" || l.At == 0 {
		t.Errorf("the look of a member: %+v", l)
	}
	if len(ev.of("look")) == 0 {
		t.Error("the screen of a member was not told that the look of the group changed")
	}
	if err := ns[0].app.SetGroupLook(context.Background(), id, "", ""); err != nil {
		t.Fatalf("the owner takes the look away: %v", err)
	}
	w.drain()
	wantLook(t, ns, id, "", "after the look was taken away")
}

func TestGroupLookOfAMemberWithoutTheRightIsRefusedEverywhere(t *testing.T) {
	w, ns, id := team(t, 3)
	ctx := context.Background()
	if err := ns[0].app.GroupSetRole(ctx, id, ns[1].nodeHex(), "admin"); err != nil {
		t.Fatalf("make an admin: %v", err)
	}
	w.drain()
	for i, n := range ns[1:] {
		if err := n.app.SetGroupLook(ctx, id, lookJSON, ""); !errors.Is(err, app.ErrNoRight) {
			t.Errorf("member %d without the right: %v, want ErrNoRight", i+1, err)
		}
	}
	w.drain()
	wantLook(t, ns, id, "", "after refused attempts")
}

func TestGroupLookLimitsAndAForeignGroup(t *testing.T) {
	_, ns, id := team(t, 2)
	ctx := context.Background()
	big := strings.Repeat("a", 32<<10+1)
	if err := ns[0].app.SetGroupLook(ctx, id, big, ""); !errors.Is(err, app.ErrBadGroup) {
		t.Errorf("a preset over the limit: %v, want ErrBadGroup", err)
	}
	if err := ns[0].app.SetGroupLook(ctx, id, lookJSON, "xyz"); !errors.Is(err, app.ErrBadGroup) {
		t.Errorf("a file id that is not 32 hex digits: %v, want ErrBadGroup", err)
	}
	other := strings.Repeat("0", 32)
	if err := ns[0].app.SetGroupLook(ctx, other, lookJSON, ""); !errors.Is(err, app.ErrNoGroup) {
		t.Errorf("a group this node is not in: %v, want ErrNoGroup", err)
	}
	if _, err := ns[0].app.GroupLook(other); !errors.Is(err, app.ErrNoGroup) {
		t.Errorf("reading the look of a group this node is not in: %v, want ErrNoGroup", err)
	}
}

// The look of one group is not the look of another.
func TestGroupLookStaysInItsGroup(t *testing.T) {
	w, ns, a := team(t, 2)
	ctx := context.Background()
	b, err := ns[0].app.CreateGroup(ctx, "Другая", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := ns[0].app.GroupInviteCreate(ctx, b.ID, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ns[1].app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := ns[0].app.SetGroupLook(ctx, a, lookJSON, ""); err != nil {
		t.Fatal(err)
	}
	w.drain()
	wantLook(t, ns, a, lookJSON, "the group it was written in")
	wantLook(t, ns, b.ID, "", "the other group")
}

// Who joins later has the look at once: it is in the history the newcomer gets.
func TestGroupLookIsThereRightAfterJoining(t *testing.T) {
	w, ns := newGroupWorld(t, 3)
	ctx := context.Background()
	g, err := ns[0].app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	join := func(n *gNode) {
		inv, err := ns[0].app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := n.app.JoinGroup(ctx, inv.Link); err != nil {
			t.Fatal(err)
		}
		w.drain()
	}
	join(ns[1])
	if err := ns[0].app.SetGroupLook(ctx, g.ID, lookJSON, ""); err != nil {
		t.Fatal(err)
	}
	w.drain()
	join(ns[2])
	wantLook(t, ns, g.ID, lookJSON, "a newcomer")
}
