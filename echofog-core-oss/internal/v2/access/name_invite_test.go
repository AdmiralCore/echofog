package access_test

import "testing"

// The link published under a name is an invitation of its own (names.md §3): the standing link is
// neither it nor touched by it, and it survives a restart.
func TestNameInvitationIsItsOwn(t *testing.T) {
	r := newListenerless(t)
	standing := r.standing(t)
	name, err := r.nl.NameInvite(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if name.Link == standing.Link || name.Standing != true {
		t.Fatalf("the name link is the standing one: %+v", name.Standing)
	}
	if again, _ := r.nl.NameInvite(t.Context()); again.Link != name.Link {
		t.Fatal("another link while the first one lasts")
	}
	if r.standing(t).Link != standing.Link {
		t.Fatal("the standing link changed")
	}
	if err := r.nl.RevokeStanding(t.Context()); err != nil {
		t.Fatal(err)
	}
	if again, _ := r.nl.NameInvite(t.Context()); again.Link != name.Link {
		t.Fatal("revoking the standing link took the name link")
	}
	next := r.standing(t)
	if err := r.nl.RevokeNameInvites(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.nl.LookupPass(name.ID.Bytes(), r.clock.Now()); ok {
		t.Fatal("a revoked name link admits")
	}
	if r.standing(t).Link != next.Link {
		t.Fatal("revoking the name link took the standing one")
	}
}
