package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// wantGroupName checks every place a node names the group: its line, its chat list and its notices.
func wantGroupName(t *testing.T, ns []*gNode, id, name, desc, when string) {
	t.Helper()
	for i, n := range ns {
		g, err := n.app.GroupInfoOf(id)
		if err != nil {
			t.Fatalf("%s: node %d: %v", when, i, err)
		}
		if g.Title != name || g.Description != desc {
			t.Errorf("%s: node %d shows %q / %q, want %q / %q", when, i, g.Title, g.Description, name, desc)
		}
		list, err := n.app.Conversations()
		if err != nil {
			t.Fatalf("%s: node %d: %v", when, i, err)
		}
		found := false
		for _, e := range list {
			if e.Ref.ID == id {
				found = true
				if e.Name != name || e.Description != desc {
					t.Errorf("%s: node %d lists %q / %q, want %q / %q", when, i, e.Name, e.Description, name, desc)
				}
			}
		}
		if !found {
			t.Errorf("%s: node %d does not list the group", when, i)
		}
	}
}

func TestGroupMetaRenameIsSeenByEveryMember(t *testing.T) {
	w, ns, id := team(t, 3)
	ctx := context.Background()
	var heard []app.ConvEntry
	cancel := ns[2].app.SubscribeChats(func(c app.ConvChange) {
		if c.Ref.ID == id && c.Reload {
			heard = append(heard, c.Conversation)
		}
	})
	defer cancel()
	if err := ns[0].app.UpdateGroup(ctx, id, "  Новое имя  ", "новое описание"); err != nil {
		t.Fatalf("the owner renames: %v", err)
	}
	w.drain()
	wantGroupName(t, ns, id, "Новое имя", "новое описание", "after the rename")
	if len(heard) == 0 || heard[len(heard)-1].Name != "Новое имя" {
		t.Errorf("the screen of a member was not told to read the chat again with the new name (%d changes)", len(heard))
	}
}

func TestGroupMetaOfAMemberWithoutTheRightIsRefusedEverywhere(t *testing.T) {
	w, ns, id := team(t, 3)
	ctx := context.Background()
	if err := ns[0].app.GroupSetRole(ctx, id, ns[1].nodeHex(), "admin"); err != nil {
		t.Fatalf("make an admin: %v", err)
	}
	w.drain()
	for i, n := range ns[1:] {
		err := n.app.UpdateGroup(ctx, id, "чужое имя", "")
		if !errors.Is(err, app.ErrNoRight) {
			t.Errorf("member %d without the right: %v, want ErrNoRight", i+1, err)
		}
		r, err := n.app.GroupRights(id, "")
		if err != nil || r.Info {
			t.Errorf("member %d: rights say Info=%v (%v)", i+1, r.Info, err)
		}
	}
	w.drain()
	wantGroupName(t, ns, id, "Команда", "рабочий чат", "after the refused renames")
	if r, err := ns[0].app.GroupRights(id, ""); err != nil || !r.Info {
		t.Errorf("the owner: Info=%v (%v)", r.Info, err)
	}
}

func TestGroupMetaOfBadValuesIsRefused(t *testing.T) {
	_, ns, id := team(t, 1)
	for _, bad := range [][2]string{{"", ""}, {"две\nстроки", ""}, {"abc‮def", ""}} {
		if err := ns[0].app.UpdateGroup(context.Background(), id, bad[0], bad[1]); !errors.Is(err, app.ErrBadGroup) {
			t.Errorf("%q: %v, want ErrBadGroup", bad[0], err)
		}
	}
}

// A member who opens an invitation of its own group sees the name the group has now.
func TestGroupMetaInPreviewOfAnInvitationForAMember(t *testing.T) {
	w, ns, id := team(t, 2)
	ctx := context.Background()
	inv, err := ns[0].app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if err := ns[0].app.UpdateGroup(ctx, id, "Переименована", "иначе"); err != nil {
		t.Fatal(err)
	}
	w.drain()
	p, err := ns[1].app.InspectGroupInvite(inv.Link)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Member || p.Title != "Переименована" || p.Description != "иначе" {
		t.Errorf("the preview of a member: member=%v %q / %q", p.Member, p.Title, p.Description)
	}
}

// The picture of a group is in the log already (PROFILE); every member's chat list carries it.
func TestGroupMetaPictureIsInEveryChatList(t *testing.T) {
	w, ns, id := team(t, 2)
	photo := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
	if err := ns[0].app.GroupPhoto(context.Background(), id, photo); err != nil {
		t.Fatalf("set the picture: %v", err)
	}
	w.drain()
	for i, n := range ns {
		list, err := n.app.Conversations()
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range list {
			if e.Ref.ID == id && string(e.Photo) != string(photo) {
				t.Errorf("node %d: the chat list has a picture of %d bytes, want %d", i, len(e.Photo), len(photo))
			}
		}
	}
}
