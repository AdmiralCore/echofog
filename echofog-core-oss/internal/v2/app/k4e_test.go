package app_test

import (
	"context"
	"testing"
)

// The other side adds first and its profile is here before we have added it: it is held back and
// counts once we have.
func TestAProfileThatCameBeforeWeAddedIsAppliedOnAdding(t *testing.T) {
	net, a, b := newChatPair(t)
	if err := a.app.SetOwnProfile(context.Background(), "Имя", nil); err != nil {
		t.Fatal(err)
	}
	a.timers.fire()
	a.befriend(t, b)
	net.run(t)
	if _, _, ok := b.app.ContactProfile(a.nodeHex()); ok {
		t.Fatal("shown before the contact is added")
	}
	b.befriend(t, a)
	if name, _, ok := b.app.ContactProfile(a.nodeHex()); !ok || name != "Имя" {
		t.Fatalf("after adding: %q, %v", name, ok)
	}
}
