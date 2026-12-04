package app_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

var profileJPEG = []byte{0xFF, 0xD8, 0xFF, 0xE0, 1, 2, 3, 4}

// A stranger of a shared space who writes first is shown by the name and the picture published there.
func TestAMessageRequestFromAMemberOfASharedSpaceIsNamed(t *testing.T) {
	w, ns, _ := team(t, 3)
	bob, carol := ns[1], ns[2]
	ctx := context.Background()
	carol.befriend(t, bob)
	if err := carol.app.SetOwnProfile(ctx, "Вера", profileJPEG); err != nil {
		t.Fatal(err)
	}
	w.published()
	if _, err := carol.app.ChatSend(ctx, dmRef(bob), app.SendReq{Text: "здравствуйте"}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	reqs, err := bob.app.Requests()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range reqs {
		if r.Ref.ID == carol.nodeHex() {
			if r.Name != "Вера" || !bytes.Equal(r.Avatar, profileJPEG) {
				t.Fatalf("the request is named %q with picture %x, want Вера and hers", r.Name, r.Avatar)
			}
			return
		}
	}
	t.Fatalf("no request of carol: %+v", reqs)
}

// A newcomer waiting for a decision is shown by the profile published in a space both are in.
func TestAJoinRequestNamesTheApplicantOfASharedSpace(t *testing.T) {
	w, ns, _ := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := bob.app.SetOwnProfile(ctx, "Боб", profileJPEG); err != nil {
		t.Fatal(err)
	}
	w.published()
	g, err := alice.app.CreateGroup(ctx, "По заявкам", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour, Approval: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	reqs, err := alice.app.GroupJoinRequests(g.ID)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("requests %+v, %v", reqs, err)
	}
	if reqs[0].Name != "Боб" || !bytes.Equal(reqs[0].Avatar, profileJPEG) {
		t.Fatalf("the request is named %q with picture %x", reqs[0].Name, reqs[0].Avatar)
	}
}

// The window hands the same profile at every start: it writes no record and does not take the ten minutes
// of a real change that comes right after.
func TestSettingTheSameProfileAgainDoesNotSpendTheTenMinutes(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := alice.app.SetOwnProfile(ctx, "Аня", profileJPEG); err != nil {
		t.Fatal(err)
	}
	w.published()
	w.clk.off.Add(int64(11 * time.Minute))
	if err := alice.app.SetOwnProfile(ctx, "Аня", profileJPEG); err != nil {
		t.Fatal(err)
	}
	if err := alice.app.SetOwnProfile(ctx, "Анна", profileJPEG); err != nil {
		t.Fatal(err)
	}
	w.published()
	if m := memberNamed(t, bob, id, alice.nodeHex()); m.Name != "Анна" {
		t.Fatalf("the change after a repeated start is held: bob sees %q", m.Name)
	}
}

// What the window shows for a refused profile or permit says what to do.
func TestProfileErrorsHaveReadableText(t *testing.T) {
	other := app.UserMessage(errors.New("x"))
	if m := app.UserMessage(app.ErrBadProfile); m == other || !strings.Contains(m, "16 КБ") {
		t.Fatalf("ErrBadProfile reads %q", m)
	}
	if m := app.UserMessage(app.ErrNoPermit); m == other || !strings.Contains(m, "разреш") {
		t.Fatalf("ErrNoPermit reads %q", m)
	}
}

// The name published in a space is not taken from somebody who is no longer in it.
func TestAFormerMemberIsNotNamedByTheSpace(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	carol.befriend(t, bob)
	if err := carol.app.SetOwnProfile(ctx, "Вера", profileJPEG); err != nil {
		t.Fatal(err)
	}
	w.published()
	if err := alice.app.GroupRemove(ctx, id, carol.nodeHex(), false); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if _, err := carol.app.ChatSend(ctx, dmRef(bob), app.SendReq{Text: "здравствуйте"}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	reqs, err := bob.app.Requests()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range reqs {
		if r.Ref.ID == carol.nodeHex() {
			if r.Name == "Вера" || len(r.Avatar) != 0 {
				t.Fatalf("the request of a former member is named %q with picture %x", r.Name, r.Avatar)
			}
			return
		}
	}
	t.Fatalf("no request of carol: %+v", reqs)
}

// At a start the same profile is written into a space whose record names this account differently.
func TestTheStartWritesTheNameIntoASpaceThatHasAnotherOne(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	for _, name := range []string{"Аня", "Анна"} { // the second one is held by the ten minutes
		if err := alice.app.SetOwnProfile(ctx, name, profileJPEG); err != nil {
			t.Fatal(err)
		}
		w.published()
	}
	w.clk.off.Add(int64(11 * time.Minute))
	if err := alice.app.SetOwnProfile(ctx, "Анна", profileJPEG); err != nil {
		t.Fatal(err)
	}
	w.published()
	if m := memberNamed(t, bob, id, alice.nodeHex()); m.Name != "Анна" {
		t.Fatalf("bob sees %q after the start, want Анна", m.Name)
	}
}
