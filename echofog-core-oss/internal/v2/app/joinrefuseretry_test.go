package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// refusedOnce is a banned third node that asked by link, was refused and removed the line.
func refusedOnce(t *testing.T) (w *gWorld, alice, carol *gNode, id, link string) {
	t.Helper()
	w, alice, _, carol, id, link = strangerWorld(t, false, true)
	if _, err := carol.app.JoinGroup(context.Background(), link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if pending, ended, _ := lineOf(t, carol, id); pending || ended != "refused" {
		t.Fatalf("the first attempt: pending %v ended %q, want refused", pending, ended)
	}
	if err := carol.app.ForgetGroup(id); err != nil {
		t.Fatal(err)
	}
	return w, alice, carol, id, link
}

// A second attempt right after the first names the reason at once, before any answer comes: the one
// asked says it no more than once in a while, so the line must not read as a wait (BAN-RETRY-PENDING).
func TestARefusalIsRememberedForTheNextAttempt(t *testing.T) {
	w, _, carol, id, link := refusedOnce(t)
	w.clk.off.Add(int64(2 * time.Second))
	g, err := carol.app.JoinGroup(context.Background(), link)
	if err != nil {
		t.Fatal(err)
	}
	if g.Pending || g.Ended != "refused" {
		t.Errorf("the answer of the second attempt: pending %v ended %q, want refused", g.Pending, g.Ended)
	}
	w.drain()
	if pending, ended, _ := lineOf(t, carol, id); pending || ended != "refused" {
		t.Errorf("the line of the second attempt: pending %v ended %q, want refused", pending, ended)
	}
}

// The one asked answers a later attempt of the same window again, and not without end.
func TestARefusalIsSentAgainButOnlyAFewTimes(t *testing.T) {
	w, _, carol, id, link := refusedOnce(t)
	ctx := context.Background()
	attempt := func(after time.Duration) {
		w.clk.off.Add(int64(after))
		if _, err := carol.app.JoinGroup(ctx, link); err != nil {
			t.Fatal(err)
		}
		w.drain()
		if err := carol.app.ForgetGroup(id); err != nil {
			t.Fatal(err)
		}
	}
	attempt(time.Minute)
	if n := refusalsTo(w, carol); n != 2 {
		t.Fatalf("%d refusals after an attempt a minute later, want 2", n)
	}
	for i := 0; i < 30; i++ {
		attempt(15 * time.Second)
	}
	if n := refusalsTo(w, carol); n != 5 {
		t.Errorf("%d refusals to one key in one window, want 5", n)
	}
}

// A ban lifted within the window: the remembered refusal does not keep the newcomer out.
func TestARememberedRefusalDoesNotHoldALiftedBan(t *testing.T) {
	app.SetBanAnswerWait(t, 200*time.Millisecond)
	w, alice, carol, id, _ := refusedOnce(t)
	ctx := context.Background()
	if err := alice.app.GroupUnban(ctx, id, carol.nodeHex()); err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.clk.off.Add(int64(2 * time.Minute))
	inv, err := alice.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := carol.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if pending, ended, _ := lineOf(t, carol, id); pending || ended != "" {
		t.Errorf("after the ban was lifted: pending %v ended %q, want a member", pending, ended)
	}
}

// What is remembered is a refusal of one link: after the ban is lifted a new link with approval reads as
// a wait for a decision, not as a closed door.
func TestARememberedRefusalIsOfOneLink(t *testing.T) {
	app.SetBanAnswerWait(t, 200*time.Millisecond)
	w, alice, carol, id, _ := refusedOnce(t)
	ctx := context.Background()
	if err := alice.app.GroupUnban(ctx, id, carol.nodeHex()); err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.clk.off.Add(int64(2 * time.Minute))
	inv, err := alice.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour, Approval: true})
	if err != nil {
		t.Fatal(err)
	}
	g, err := carol.app.JoinGroup(ctx, inv.Link)
	if err != nil {
		t.Fatal(err)
	}
	if !g.Pending || g.Ended != "" {
		t.Errorf("the answer to the new link: pending %v ended %q, want a wait", g.Pending, g.Ended)
	}
	w.drain()
	if pending, ended, _ := lineOf(t, carol, id); !pending || ended != "" {
		t.Errorf("the line of the new link: pending %v ended %q, want a wait", pending, ended)
	}
}
