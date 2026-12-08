package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// A banned account that pastes an old link is told it was removed, not left waiting to be let in
// (JOIN-REFUSE-1). Its own log holds the ban; the maker is still asked, since the lifting of a ban
// does not reach the banned.
func TestABannedAccountIsToldItWasRemoved(t *testing.T) {
	app.SetBanAnswerWait(t, 200*time.Millisecond)
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	inv, err := alice.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.app.GroupRemove(ctx, id, bob.nodeHex(), true); err != nil {
		t.Fatal(err)
	}
	w.drain()
	_, err = bob.app.JoinGroup(ctx, inv.Link)
	w.drain()
	if !errors.Is(err, app.ErrRemovedHere) {
		t.Fatalf("join by an old link after a ban: %v, want ErrRemovedHere", err)
	}
	if msg := app.UserMessage(err); !strings.Contains(msg, "Вас удалили из этого пространства") {
		t.Errorf("the message %q does not say the removal", msg)
	}
	gs, err := bob.app.Groups()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range gs {
		if g.ID == id && (g.Pending || g.Ended != "banned") {
			t.Errorf("the line: pending %v ended %q, want a banned line", g.Pending, g.Ended)
		}
	}
}

// A ban that was lifted: the banned copy still holds it, and the maker's answer during the wait lets
// the join succeed without a refusal.
func TestAJoinAfterALiftedBanSucceeds(t *testing.T) {
	app.SetBanAnswerWait(t, 5*time.Second)
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := alice.app.GroupRemove(ctx, id, bob.nodeHex(), true); err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.clk.off.Add(int64(11 * time.Minute))
	if err := alice.app.GroupUnban(ctx, id, bob.nodeHex()); err != nil {
		t.Fatal(err)
	}
	w.drain()
	inv, err := alice.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-done:
				return
			case <-time.After(20 * time.Millisecond):
				w.drain()
			}
		}
	}()
	_, err = bob.app.JoinGroup(ctx, inv.Link)
	close(done)
	<-stopped
	if err != nil {
		t.Fatalf("join after the ban was lifted: %v", err)
	}
	w.drain()
	if got := memberRoles(t, alice, id); len(got) != 2 {
		t.Fatalf("alice lists %v, want bob back", got)
	}
}

// A send in a timeout names the time it ends, not "no right".
func TestASendInATimeoutNamesItsEnd(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := alice.app.GroupTimeout(ctx, id, bob.nodeHex(), 10); err != nil {
		t.Fatal(err)
	}
	w.drain()
	_, err := bob.app.ChatSend(ctx, gref(id, ""), app.SendReq{Text: "можно?"})
	if !errors.Is(err, convlog.ErrForbidden) {
		t.Fatalf("send in a timeout: %v, want a refusal that is still ErrForbidden", err)
	}
	until := w.clk.Now().Add(10 * time.Minute).Local()
	if msg := app.UserMessage(err); !strings.HasPrefix(msg, "Вы в тайм-ауте до ") || !strings.Contains(msg, until.Format("15:04")) {
		t.Errorf("the message %q, want the end of the timeout about %s", msg, until.Format("15:04"))
	}
}
