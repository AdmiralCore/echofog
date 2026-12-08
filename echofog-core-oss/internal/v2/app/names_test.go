package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/names"
)

type fakeNames struct {
	person names.Person
	err    error
	marks  map[[32]byte]names.Mark
}

func (f *fakeNames) Lookup(context.Context, string) (names.Person, error) { return f.person, f.err }

func (f *fakeNames) PinnedAs(name string) ([32]byte, names.Mark, bool) {
	for node, m := range f.marks {
		if m.Name == name {
			return node, m, true
		}
	}
	return [32]byte{}, names.Mark{}, false
}

func (f *fakeNames) Pin(node [32]byte, p names.Person) error {
	f.marks[node] = names.Mark{Name: p.Name, Account: p.Account, Checked: p.Checked, Confirmed: true}
	return nil
}

func newFakeNames() *fakeNames {
	return &fakeNames{marks: map[[32]byte]names.Mark{}, person: names.Person{
		Name: "alice", Account: keys.AKey{1}, Reach: contactURL, Checked: time.Unix(1000, 0)}}
}

func TestAddByNameAddsAndPins(t *testing.T) {
	r, f := newRig(t, app.ModePublic), newFakeNames()
	got, err := r.a.AddByName(context.Background(), f, "alice", false, nil)
	if err != nil || got.Status != "ok" || got.Node != hx(nid(7)) {
		t.Fatalf("%+v, %v", got, err)
	}
	if m := f.marks[nid(7)]; m.Name != "alice" {
		t.Fatalf("not pinned: %+v", m)
	}
}

// 1083: a name that leads to another key than the pinned one adds nothing until the user says so.
func TestAddByNameAsksAboutAChangedKey(t *testing.T) {
	r, f := newRig(t, app.ModePublic), newFakeNames()
	f.marks[nid(9)] = names.Mark{Name: "alice", Account: keys.AKey{2}}
	got, err := r.a.AddByName(context.Background(), f, "alice", false, nil)
	if err != nil || got.Status != "key-changed" || got.Node != "" || len(r.ln.redeemed) != 0 {
		t.Fatalf("%+v, %v, redeemed %d", got, err, len(r.ln.redeemed))
	}
	if got, err = r.a.AddByName(context.Background(), f, "alice", true, nil); err != nil || got.Status != "ok" {
		t.Fatalf("with the user's yes: %+v, %v", got, err)
	}
}

func TestAddByNameAsksBeforeDialingTheEntryOfTheLink(t *testing.T) {
	r, f := newRig(t, app.ModePublic), newFakeNames()
	r.ln.redeemErr = links.ErrEntryNeedsConsent
	got, err := r.a.AddByName(context.Background(), f, "alice", false, nil)
	if err != nil || got.Status != "entry-needs-consent" || len(f.marks) != 0 {
		t.Fatalf("%+v, %v", got, err)
	}
	allowed := ""
	got, err = r.a.AddByName(context.Background(), f, "alice", false, func(link string) error {
		allowed, r.ln.redeemErr = link, nil
		return nil
	})
	if err != nil || got.Status != "ok" || allowed != contactURL {
		t.Fatalf("%+v, %v, allowed %q", got, err, allowed)
	}
}

func TestAddByNameSaysWhyNothingWasFound(t *testing.T) {
	r, f := newRig(t, app.ModePublic), newFakeNames()
	for err, want := range map[error]string{names.ErrNotFound: "not-found", names.ErrNoRelay: "no-relay",
		names.ErrTooHard: "too-hard", names.ErrUnavailable: "unavailable"} {
		f.err = err
		if got, e := r.a.AddByName(context.Background(), f, "alice", false, nil); e != nil || got.Status != want {
			t.Errorf("%v: %+v, %v", err, got, e)
		}
	}
}
