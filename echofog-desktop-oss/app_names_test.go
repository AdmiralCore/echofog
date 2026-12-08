package main

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	api "github.com/echofog/echofog-core/pkg/api/node"
)

// fakeNames stands for the core: it records what it was asked and answers as set.
type fakeNames struct {
	asked []string
	err   error
}

func (f *fakeNames) note(format string, args ...any) {
	f.asked = append(f.asked, fmt.Sprintf(format, args...))
}

func (f *fakeNames) NamesState() (api.NamesStateDTO, error) {
	f.note("state")
	return api.NamesStateDTO{Available: true, Name: "alice"}, f.err
}

func (f *fakeNames) NamesClaim(name string, findable bool) (api.NamesAnswerDTO, error) {
	f.note("claim %s %v", name, findable)
	if findable {
		return api.NamesAnswerDTO{Status: "names-needs-hidden"}, f.err
	}
	return api.NamesAnswerDTO{Status: "ok"}, f.err
}

func (f *fakeNames) NamesSetFindable(on bool) (api.NamesAnswerDTO, error) {
	f.note("findable %v", on)
	return api.NamesAnswerDTO{Status: "names-needs-hidden"}, f.err
}

func (f *fakeNames) NamesRelease() (api.NamesAnswerDTO, error) {
	f.note("release")
	return api.NamesAnswerDTO{Status: "ok"}, f.err
}

func (f *fakeNames) NamesSearch(prefix string) (api.NamesFoundDTO, error) {
	f.note("search %s", prefix)
	return api.NamesFoundDTO{Status: "ok", Names: []string{"alice"}, More: true}, f.err
}

func (f *fakeNames) NamesAdd(name string, consent, newKey bool) (api.NamesAddedDTO, error) {
	f.note("add %s %v %v", name, consent, newKey)
	return api.NamesAddedDTO{Status: "key-changed", MovedVerified: true}, f.err
}

func (f *fakeNames) NamesOfContact(peerID string) (api.NamesContactDTO, error) {
	f.note("of %s", peerID)
	return api.NamesContactDTO{Status: "ok", Name: "bob"}, f.err
}

func (f *fakeNames) NamesCheckContact(peerID string) (api.NamesContactDTO, error) {
	f.note("check %s", peerID)
	return api.NamesContactDTO{Status: "unavailable", Name: "bob"}, f.err
}

func (f *fakeNames) NamesSetWeekly(on bool) error {
	f.note("weekly %v", on)
	return f.err
}

// Every name method of the window asks the core with what it was given and hands the answer back as it is, a refusal
// such as names-needs-hidden included.
func TestNamesAreAskedOfTheCore(t *testing.T) {
	core := &fakeNames{}
	a := &App{names: core}
	st, err := a.NamesState()
	if err != nil || !st.Available || st.Name != "alice" {
		t.Fatalf("state: %+v %v", st, err)
	}
	if got, err := a.NamesClaim("alice", true); err != nil || got.Status != "names-needs-hidden" {
		t.Fatalf("claim to be found with a listener: %+v %v", got, err)
	}
	if got, err := a.NamesClaim("alice", false); err != nil || got.Status != "ok" {
		t.Fatalf("claim: %+v %v", got, err)
	}
	if got, err := a.NamesSetFindable(true); err != nil || got.Status != "names-needs-hidden" {
		t.Fatalf("findable: %+v %v", got, err)
	}
	_, _ = a.NamesRelease()
	if got, err := a.NamesSearch("ali"); err != nil || len(got.Names) != 1 || !got.More {
		t.Fatalf("search: %+v %v", got, err)
	}
	if got, err := a.NamesAdd("bob", true, false); err != nil || got.Status != "key-changed" || !got.MovedVerified {
		t.Fatalf("add: %+v %v", got, err)
	}
	if got, err := a.NamesOfContact("ab"); err != nil || got.Name != "bob" {
		t.Fatalf("of contact: %+v %v", got, err)
	}
	if got, err := a.NamesCheckContact("cd"); err != nil || got.Status != "unavailable" {
		t.Fatalf("check: %+v %v", got, err)
	}
	_ = a.NamesSetWeekly(true)
	want := []string{"state", "claim alice true", "claim alice false", "findable true", "release", "search ali",
		"add bob true false", "of ab", "check cd", "weekly true"}
	if !slices.Equal(core.asked, want) {
		t.Fatalf("the core was asked %q", core.asked)
	}
	core.err = errors.New("core failed")
	if _, err := a.NamesSearch("ali"); !errors.Is(err, core.err) {
		t.Fatalf("an error of the core: %v", err)
	}
}

// Before the node runs names are not available, so the window shows nothing of them; with a node that has no protocol 2
// session the same.
func TestNamesWithoutANode(t *testing.T) {
	a := &App{}
	if st, err := a.NamesState(); err != nil || st.Available {
		t.Fatalf("state without a node: %+v %v", st, err)
	}
	if _, err := a.NamesClaim("alice", false); !errors.Is(err, errNodeNotStarted) {
		t.Fatalf("claim without a node: %v", err)
	}
	if err := a.NamesSetWeekly(true); !errors.Is(err, errNodeNotStarted) {
		t.Fatalf("weekly without a node: %v", err)
	}
	a.api = &api.NodeApi{}
	if st, err := a.NamesState(); err != nil || st.Available {
		t.Fatalf("state without a session: %+v %v", st, err)
	}
	if _, err := a.NamesRelease(); !errors.Is(err, api.ErrV2NotBuilt) {
		t.Fatalf("release without a session: %v", err)
	}
}
