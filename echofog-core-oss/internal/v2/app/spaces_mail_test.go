package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// The picture of a group has to fit one letter to a member with its event.
func TestAGroupPictureAboveTheLimitIsRefused(t *testing.T) {
	_, ns := newGroupWorld(t, 1)
	alice := ns[0]
	ctx := context.Background()
	g, err := alice.app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	photo := make([]byte, app.GroupPhotoMax+1)
	copy(photo, "\xff\xd8\xff\xe0")
	if err := alice.app.GroupPhoto(ctx, g.ID, photo); !errors.Is(err, app.ErrPhotoTooBig) || !errors.Is(err, app.ErrRequest) {
		t.Errorf("a picture too big: %v", err)
	}
	if err := alice.app.GroupPhoto(ctx, g.ID, photo[:app.GroupPhotoMax]); err != nil {
		t.Errorf("the largest picture: %v", err)
	}
	if got := app.UserMessage(app.ErrPhotoTooBig); got != "Фото больше 48 КБ даже после сжатия, выберите меньше" {
		t.Errorf("the words for a picture too big: %q", got)
	}
}

// What a letter of a member carries about a shared space is taken as if it came over a session; from
// somebody who shares no space nothing is.
func TestTheAppTakesTheLetterOfAMember(t *testing.T) {
	w, ns := newGroupWorld(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	g, err := alice.app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := alice.app.UpdateGroup(ctx, g.ID, "Новое имя", ""); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	var pm *chatpb.PersonalMessageProto
	for _, l := range w.queue {
		if l.to == bob.node && len(l.pm.GetConvEvent()) > 0 {
			pm = l.pm
		}
	}
	w.queue = nil
	w.mu.Unlock()
	if pm == nil {
		t.Fatal("no event for the member")
	}
	door := bob.app.SpaceLetters()
	if door.Member(carol.pub) || !door.Member(alice.pub) {
		t.Fatalf("members: carol %v, alice %v", door.Member(carol.pub), door.Member(alice.pub))
	}
	name := func() string {
		in, err := bob.app.GroupInfoOf(g.ID)
		if err != nil {
			t.Fatal(err)
		}
		return in.Title
	}
	if err := door.TakeMember(ctx, carol.pub, pm); err != nil || name() != "Команда" {
		t.Fatalf("from a stranger: %v, the name is %q", err, name())
	}
	if err := door.TakeMember(ctx, alice.pub, pm); err != nil || name() != "Новое имя" {
		t.Errorf("from the member: %v, the name is %q", err, name())
	}
}
