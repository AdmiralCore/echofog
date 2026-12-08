package access_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

func (r *listenerless) groupPass(t *testing.T, space string) access.Info {
	t.Helper()
	in, err := r.nl.GroupPass(t.Context(), space)
	if err != nil {
		t.Fatalf("group pass of %q: %v", space, err)
	}
	return in
}

// A group pass is one per space, admits many times without becoming a personal one, and comes with
// the card a reach record carries.
func TestReachGroupPass(t *testing.T) {
	r := newListenerless(t)
	a := r.groupPass(t, "space-a")
	if a.Kind != access.Group || a.State != access.Active || len(a.Secret) != 16 || a.Space != "space-a" {
		t.Fatalf("pass %+v", a.Kind)
	}
	c, err := objects.VerifyCard(a.Card, r.clock.Now())
	if err != nil {
		t.Fatalf("card: %v", err)
	}
	if c.Scope != objects.ScopeInvite || len(c.Body.GetAddrs()) != 0 || !bytes.Equal(c.Body.GetInviteId(), handshake.PassID(a.Secret)) || len(a.Card) > 1024 {
		t.Fatalf("card of %d bytes, scope %v", len(a.Card), c.Scope)
	}
	if again := r.groupPass(t, "space-a"); !bytes.Equal(again.Secret, a.Secret) {
		t.Fatal("asking again made another pass")
	}
	b := r.groupPass(t, "space-b")
	if bytes.Equal(a.Secret, b.Secret) {
		t.Fatal("two spaces share a secret")
	}
	for i := 0; i < 3; i++ {
		if p, ok := r.nl.LookupPass(a.ID.Bytes(), r.clock.Now()); !ok || p.Personal {
			t.Fatal("a group pass admits, and is not personal")
		}
	}
	if _, err := r.nl.Redeem(t.Context(), access.RedeemRequest{PassID: a.ID, Node: contactID(1)}); !errors.Is(err, access.ErrNotInvitation) {
		t.Fatalf("a group pass was redeemed: %v", err)
	}
	list, err := r.nl.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range list {
		if in.Kind == access.Group {
			t.Fatal("group passes are not on the passes screen")
		}
	}
	// it stays after a restart
	r.openListenerless(t)
	if again := r.groupPass(t, "space-a"); !bytes.Equal(again.Secret, a.Secret) {
		t.Fatal("a restart lost the pass")
	}
}

// Rotation revokes the old pass of the space at once and leaves the other spaces.
func TestReachGroupPassRotation(t *testing.T) {
	r := newListenerless(t)
	a, b := r.groupPass(t, "space-a"), r.groupPass(t, "space-b")
	if err := r.nl.RotateGroup("space-a"); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if _, ok := r.nl.LookupPass(a.ID.Bytes(), r.clock.Now()); ok {
		t.Fatal("the old pass still admits")
	}
	if _, ok := r.nl.LookupPass(b.ID.Bytes(), r.clock.Now()); !ok {
		t.Fatal("another space lost its pass")
	}
	if next := r.groupPass(t, "space-a"); bytes.Equal(next.Secret, a.Secret) {
		t.Fatal("the same secret came back")
	}
	r.openListenerless(t)
	if _, ok := r.nl.LookupPass(a.ID.Bytes(), r.clock.Now()); ok {
		t.Fatal("a restart brought the revoked pass back")
	}
}

// The entry node keeps a bounded number of IDs: group passes come after the contacts the user
// keeps and before the redeemers not yet accepted.
func TestReachGroupPassesInTheRegistrationOrder(t *testing.T) {
	r := newListenerless(t)
	if _, err := r.nl.Grant(t.Context(), contactID(1), contactID(2), true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.nl.Grant(t.Context(), contactID(3), contactID(2), false); err != nil {
		t.Fatal(err)
	}
	g := r.groupPass(t, "space-a")
	var kinds []string
	for _, in := range r.nl.Reachable() {
		k := in.Kind.String()
		if in.Pending {
			k = "pending"
		}
		kinds = append(kinds, k)
	}
	if len(kinds) != 3 || kinds[0] != "personal" || kinds[1] != "group" || kinds[2] != "pending" || g.Kind.String() != "group" {
		t.Fatalf("order %v", kinds)
	}
}
