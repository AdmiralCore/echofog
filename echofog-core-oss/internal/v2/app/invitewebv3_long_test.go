package app_test

import (
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// SPACE-WEBLINK-3: a :3 invitation of about 2.2 thousand characters goes through the https form and
// comes back as the :3 link it was; a :2 one too; a form that is none comes back as it is.
func TestWebFormOfALongInvitationComesBack(t *testing.T) {
	long := strings.Repeat("aB3_-", 440) // 2200 characters
	page := "https://" + objects.DefaultJoinPage + "/join/#group/"
	if got, want := app.UnwebInviteForTest(page+"v3_"+long), "echofog-group:3:"+long; got != want {
		t.Fatalf(":3 came back as %.40q (%d)", got, len(got))
	}
	two := "eyJ" + long
	if got, want := app.UnwebInviteForTest(page+two), "echofog-group:2:"+two; got != want {
		t.Fatalf(":2 came back as %.40q (%d)", got, len(got))
	}
	for _, other := range []string{
		"https://" + objects.DefaultJoinPage + "/join/#contact/" + long,
		"http://" + objects.DefaultJoinPage + "/join/#group/v3_" + long,
		"https://u@" + objects.DefaultJoinPage + "/join/#group/v3_" + long,
		"echofog-group:3:" + long,
		"",
		"https://",
	} {
		if got := app.UnwebInviteForTest(other); got != other {
			t.Errorf("%.50q changed into %.50q", other, got)
		}
	}
}
