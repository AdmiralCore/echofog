package objects_test

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

// SPACE-WEBLINK-3: the join page of a profile is the one it chose when that names a page, else the build's.
func TestJoinPageOfTakesTheChosenPageOnlyWhenItIsOne(t *testing.T) {
	if got := objects.JoinPageOf(""); got != objects.DefaultJoinPage {
		t.Fatalf("no choice gave %q", got)
	}
	if got := objects.JoinPageOf("join.example.org/echofog"); got != "join.example.org/echofog" {
		t.Fatalf("a page with a path gave %q", got)
	}
	if got := objects.JoinPageOf("join.example.org"); got != "join.example.org" {
		t.Fatalf("a bare host gave %q", got)
	}
	for _, bad := range []string{"https://join.example.org", "/page", "a b", "host?x=1", "host#frag", "user@host", "ho" + string(rune(92)) + "st"} {
		if got := objects.JoinPageOf(bad); got != objects.DefaultJoinPage {
			t.Errorf("%q gave %q, want the build's page", bad, got)
		}
	}
}
