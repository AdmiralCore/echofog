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
		wrong-app-password link-wrong-digits unlock-profile link-unavailable not-caught-up lanes-exhausted linked-copy read-only-device
		link-broken link-old-version link-expired link-clock link-address link-bad account-copy-wrong
		account-copy-other account-copy-password camera-only album-size no-such-file phone-settings
		nothing-to-export slow-mode bad-profile no-permit own-link blocked-list-full contact-blocked
		invite-too-long key-not-enough bad-alias no-contact too-many-contacts bad-access-mode not-hidden
		bad-channel bad-role bad-sound voice-gone voice-too-long voice-unreadable look-file file-busy-state
		photo-too-big bad-request too-many-invites no-pass link-waiting link-not-revocable no-domestic-entry
		network-unsupported network-running admission-expired admission-pending no-chat doodle-base
		doodle-bad not-available no-client bad-client clients-full exit-off exit-ttl whole-unbuilt
		whole-unsupported needs-admin whole-stop-failed vpn-needed not-an-exit vpn-running proxy-not-local
		no-exit bad-message empty-message message-too-long cannot-forward forward-not-local forward-too-big
		bad-notify-mode not-a-game game-bad-move game-not-your-turn game-too-early pixel-wait
		pixel-unconfirmed pixel-needs-moderator pixel-off pixel-bad bad-avatar avatar-too-often group-closed
		saved-full bad-saved already-member group-file-version group-file-wrong dice-room-off dice-too-many
		dice-under-way dice-not-here no-such-die dice-too-often room-switch-off too-often bad-group
		timed-out removed-from-space no-right transfer-later owner-stays leave-first no-member no-transfer
		bad-file file-too-large album-count album-kind too-many-transfers failed ef-link-other-version
		ef-link-clock ef-link-unreachable ef-link-revoked ef-link-not-a-link ef-link-card-unreachable ef-link-damaged ef-link-expired
		ef-link-no-public ef-link-no-inviter ef-link-failed exit-unknown exit-no-cover exit-unreachable
		exit-busy exit-policy exit-rate-limited exit-no-path screen-other-version screen-no-cover
		screen-quota next-version own-relay-later bad-proxy tor-no-proxy bad-anonymity bad-proxy-form
		bad-call-route proxy-silent tor-first anonymity-values selftest-later selftest-failed
		selftest-no-network volunteer-disk volunteer-traffic whole-always-on tunnel-lost whole-failed
		no-exit-open-link entries-not-newer entries-bad-signature entries-expired entry-unreadable
		restart-failed access-mode-v2 old-contact-link lan-v2-only lan-values lan-unnamed-network contact-link-v2
		sound-unreadable picture-unreadable voice-v2 album-v2 exit-free bad-country v2-no-own-proxy
		network-class hidden-needs-address mention-unknown calls-off call-already call-join-failed
		call-action-failed file-not-prepared one-profile alias-needed entry-check-added-only privacy-value`)
	other := app.UserMessage(errors.New("anything else"))
	seen := map[string]bool{}
	var got []string
	for _, e := range errorCodes() {
		if e.text == "" || (e.text == other) != (e.code == "failed") || seen[e.text] {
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
