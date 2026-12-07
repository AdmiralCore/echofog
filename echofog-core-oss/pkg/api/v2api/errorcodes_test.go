package v2api

import (
	"errors"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// 1069: the codes are what the windows have their words under, so they do not change.
func TestTheErrorCodesAreStable(t *testing.T) {
	want := strings.Fields(`link-invite-expired link-invite-used link-invite-wrong link-not-primary link-confirm-owner
		wrong-app-password link-wrong-digits unlock-profile link-unavailable not-caught-up read-only-device link-broken link-old-version
		link-expired link-clock link-address link-bad account-copy-wrong account-copy-other account-copy-password
		camera-only album-size no-such-file phone-settings nothing-to-export`)
	other := app.UserMessage(errors.New("anything else"))
	seen := map[string]bool{}
	var got []string
	for _, e := range errorCodes() {
		if e.text == "" || e.text == other || seen[e.text] {
			t.Errorf("%s: the text %q does not name one failure", e.code, e.text)
		}
		seen[e.text] = true
		got = append(got, e.code)
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("codes = %v", got)
	}
}

func TestAKnownTextCarriesItsCode(t *testing.T) {
	text := app.UserMessage(app.ErrLinkLocked)
	if got := CodedMessage(text); got != "ef:unlock-profile|"+text {
		t.Fatalf("got %q", got)
	}
	for _, as := range []string{"", "something else", CodedMessage(text)} {
		if got := CodedMessage(as); got != as {
			t.Fatalf("%q became %q", as, got)
		}
	}
}
