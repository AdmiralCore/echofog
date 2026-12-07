package app_test

import (
	"errors"
	"regexp"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
)

func TestTheSafetyCodeIsTheSameOnBothSides(t *testing.T) {
	_, alice, bob := newChatPair(t)
	b := alice.befriend(t, bob)
	a := bob.befriend(t, alice)
	here, _, err := alice.app.Safety(b)
	if err != nil {
		t.Fatal(err)
	}
	there, _, err := bob.app.Safety(a)
	if err != nil {
		t.Fatal(err)
	}
	if here != there || !regexp.MustCompile(`^(\d{5} ){11}\d{5}$`).MatchString(here) {
		t.Fatalf("codes %q and %q", here, there)
	}
	if app.SafetyCode(alice.node, bob.node) != here || app.SafetyCode(bob.node, alice.node) != here {
		t.Fatal("the code depends on the order, or is not the code of the two accounts")
	}
	if app.SafetyCode(alice.node, [32]byte{1}) == here {
		t.Fatal("another account, the same code")
	}
}

// The value is fixed: a client that computes it another way would raise a false alarm.
func TestTheSafetyCodeIsStable(t *testing.T) {
	const want = "90968 23599 30034 16854 52739 65524 30725 17138 87214 17649 45324 46678"
	if got := app.SafetyCode([32]byte{1}, [32]byte{2}); got != want {
		t.Fatalf("code %q", got)
	}
}

func TestTheVerifiedMark(t *testing.T) {
	_, alice, bob := newChatPair(t)
	b := alice.befriend(t, bob)
	verified := func() bool {
		t.Helper()
		_, v, err := alice.app.Safety(b)
		if err != nil {
			t.Fatal(err)
		}
		list, err := alice.app.Contacts()
		if err != nil || len(list) != 1 || list[0].Verified != v {
			t.Fatalf("contacts %+v %v, verified %v", list, err, v)
		}
		return v
	}
	if verified() {
		t.Fatal("verified before anyone compared")
	}
	if err := alice.app.SetVerified(b, true); err != nil {
		t.Fatal(err)
	}
	// a rename, a block and back, and a link to the same account (another of its devices) keep it
	if err := alice.app.SetAlias(b, "Аня"); err != nil {
		t.Fatal(err)
	}
	if err := alice.app.Block(b); err != nil {
		t.Fatal(err)
	}
	if err := alice.app.Unblock(b); err != nil {
		t.Fatal(err)
	}
	alice.befriend(t, bob)
	if !verified() {
		t.Fatal("the mark was lost")
	}
	if err := alice.app.SetVerified(b, false); err != nil || verified() {
		t.Fatalf("the mark stays: %v", err)
	}
	if err := alice.app.SetVerified(b, true); err != nil {
		t.Fatal(err)
	}
	if err := alice.app.DeleteContact(b); err != nil {
		t.Fatal(err)
	}
	if _, _, err := alice.app.Safety(b); !errors.Is(err, app.ErrNoContact) {
		t.Fatalf("a safety code for no contact: %v", err)
	}
	if err := alice.app.SetVerified(b, true); !errors.Is(err, app.ErrNoContact) {
		t.Fatalf("a mark for no contact: %v", err)
	}
	alice.befriend(t, bob)
	if verified() {
		t.Fatal("a contact added anew is verified")
	}
}
