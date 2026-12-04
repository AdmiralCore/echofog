package app_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// CALL-NAMES-1: a member of a call is named by this device's alias of the contact, else by the profile
// the account published in a shared space.
func TestCallNameIsTheAliasThenTheSpaceProfileThenNothing(t *testing.T) {
	w, ns, _ := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	face := []byte{0xFF, 0xD8, 0xFF, 0xE0, 1, 2, 3}
	if err := alice.app.SetOwnProfile(ctx, "Аня", face); err != nil {
		t.Fatal(err)
	}
	w.drain()

	name, avatar := bob.app.CallName(alice.nodeHex())
	if name != "Аня" || !bytes.Equal(avatar, face) {
		t.Fatalf("a member of a shared space: %q %x, want the published name and picture", name, avatar)
	}

	bob.befriend(t, alice)
	if err := bob.app.SetAlias(alice.nodeHex(), "Соседка"); err != nil {
		t.Fatal(err)
	}
	name, avatar = bob.app.CallName(alice.nodeHex())
	if name != "Соседка" || !bytes.Equal(avatar, face) {
		t.Fatalf("a contact: %q %x, want the alias of this device and the picture of the profile", name, avatar)
	}

	if name, avatar = bob.app.CallName(carol.nodeHex()); name != "" || avatar != nil {
		t.Fatalf("a member without a profile got %q %x", name, avatar)
	}
	for _, id := range []string{strings.Repeat("ab", 32), "", "not an id"} {
		if name, avatar = bob.app.CallName(id); name != "" || avatar != nil {
			t.Fatalf("somebody nobody knows (%q) got %q %x", id, name, avatar)
		}
	}
}
