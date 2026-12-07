package mobile

import (
	"testing"

	"github.com/echofog/echofog-core/pkg/api/v2api"
)

// 1069: what the phone's window gets names the failure, with the Russian text behind it.
func TestAFailedCallOfTheWindowCarriesItsCode(t *testing.T) {
	startOne(t)
	_, err := Call("SetSettings", `[{}]`)
	if want := "ef:phone-settings|" + errPhoneSettings.Error(); err == nil || err.Error() != want {
		t.Fatalf("err = %v", err)
	}
	for code, text := range map[string]string{
		"camera-only": errCameraOnly.Error(), "no-such-file": errNoSuchFile.Error(), "nothing-to-export": errExportKind.Error(),
	} {
		if got := v2api.ErrorCode(text); got != code {
			t.Errorf("%q: code %q, want %q", text, got, code)
		}
	}
}
