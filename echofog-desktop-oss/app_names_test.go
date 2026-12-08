package main

import (
	"errors"
	"testing"

	api "github.com/echofog/echofog-core/pkg/api/node"
)

// The name methods of the window are the core's: without a node they say so, and with a node that has no protocol 2
// session names are not available, which hides them.
func TestNamesAreAskedOfTheCore(t *testing.T) {
	a := &App{}
	if _, err := a.NamesClaim("alice", false); !errors.Is(err, errNodeNotStarted) {
		t.Fatalf("claim without a node: %v", err)
	}
	if _, err := a.NamesSearch("ali"); !errors.Is(err, errNodeNotStarted) {
		t.Fatalf("search without a node: %v", err)
	}
	if st, err := a.NamesState(); err != nil || st.Available {
		t.Fatalf("state without a node: %+v %v", st, err)
	}
	a.api = &api.NodeApi{}
	var st api.NamesStateDTO
	st, err := a.NamesState()
	if err != nil || st.Available {
		t.Fatalf("state without a session: %+v %v", st, err)
	}
	for what, call := range map[string]func() error{
		"claim":    func() error { _, err := a.NamesClaim("alice", true); return err },
		"findable": func() error { _, err := a.NamesSetFindable(true); return err },
		"release":  func() error { _, err := a.NamesRelease(); return err },
		"search":   func() error { _, err := a.NamesSearch("ali"); return err },
		"add":      func() error { _, err := a.NamesAdd("alice", false, false); return err },
		"contact":  func() error { _, err := a.NamesOfContact("00"); return err },
		"check":    func() error { _, err := a.NamesCheckContact("00"); return err },
		"weekly":   func() error { return a.NamesSetWeekly(true) },
	} {
		if err := call(); !errors.Is(err, api.ErrV2NotBuilt) {
			t.Errorf("%s without a session: %v", what, err)
		}
	}
}
