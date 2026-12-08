package main

import (
	"errors"
	"fmt"
	"testing"

	api "github.com/echofog/echofog-core/pkg/api/node"
)

// The window gets of an error its text alone: the refusal of the hidden mode reaches it as its code.
func TestTheRefusalOfTheHiddenModeReachesTheWindowAsItsCode(t *testing.T) {
	for _, err := range []error{api.ErrAccessNoListen, fmt.Errorf("mode: %w", api.ErrAccessNoListen)} {
		if got := windowAccessError(err); got == nil || got.Error() != api.AccessNoListenCode {
			t.Fatalf("windowAccessError(%q) = %v, want the code", err, got)
		}
	}
	other := errors.New("другое")
	if got := windowAccessError(other); got != other {
		t.Fatalf("another error was changed: %v", got)
	}
	if got := windowAccessError(nil); got != nil {
		t.Fatalf("no error became %v", got)
	}
}
