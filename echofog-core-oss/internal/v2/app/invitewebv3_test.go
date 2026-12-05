package app_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// INVITE-WEB-V3-1: the built-in join page carries a path, and an invitation of a node without a listener
// goes to it and comes back as the :3 link it was.
func TestInviteWebFormOfANodeWithoutAListener(t *testing.T) {
	spaceJoinHost = objects.DefaultJoinPage
	defer func() { spaceJoinHost = "" }()
	w, ns, id, _ := spaceTeam(t, 2)
	alice, bob := ns[0], ns[1]
	inv, err := bob.app.GroupInviteCreate(context.Background(), id, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	data, three := strings.CutPrefix(inv.Link, "echofog-group:3:")
	if !three {
		t.Fatalf("a node without a listener writes %.20s", inv.Link)
	}
	want := "https://" + objects.DefaultJoinPage + "/join/#group/v3_" + data
	if inv.Web != want {
		t.Fatalf("web link %.90q, want %.90q", inv.Web, want)
	}
	direct, err := alice.app.InspectGroupInvite(inv.Link)
	if err != nil {
		t.Fatal(err)
	}
	if pv, err := alice.app.InspectGroupInvite(inv.Web); err != nil || pv.GroupID != direct.GroupID {
		t.Fatalf("inspect by the web link: %+v, %v", pv, err)
	}
	for _, bad := range []string{
		"https://u@" + objects.DefaultJoinPage + "/join/#group/v3_" + data,
		"https://" + objects.DefaultJoinPage + "?x=1/join/#group/v3_" + data,
	} {
		if _, err := alice.app.InspectGroupInvite(bad); err == nil {
			t.Errorf("%.80q is taken", bad)
		}
	}
}
