package mobile

import (
	"strings"
	"testing"
)

// Without a core for user names the page is told so and shows nothing of them; a call that would do something is
// refused with a text and does not pretend to have happened.
func TestUserNamesAreNotAvailableOnThePhoneYet(t *testing.T) {
	startApp(t, t.TempDir(), &fakeCallbacks{}, &xorStore{}, "")
	defer func() { _ = Stop() }()
	if st := must[namesState](t, "NamesState"); st.Available {
		t.Fatalf("NamesState = %+v, want not available", st)
	}
	for _, c := range []struct {
		name string
		args []any
	}{
		{"NamesClaim", []any{"secretname", true}},
		{"NamesAdd", []any{"secretname", false, false}},
		{"NamesSearch", []any{"secretname"}},
		{"NamesSetWeekly", []any{true}},
	} {
		_, err := page[any](t, c.name, c.args...)
		if err == nil || err.Error() == "" || strings.Contains(err.Error(), "secretname") {
			t.Errorf("%s = %v, want a refusal that does not repeat the name", c.name, err)
		}
	}
}
