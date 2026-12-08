package app_test

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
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

// The held profile counts also when the contact is made by accepting a request or by the news of a
// personal link.
func TestAHeldProfileIsAppliedWhenAStrangerBecomesAContact(t *testing.T) {
	for name, add := range map[string]func(a, b *chatNode) error{
		"request accepted": func(a, b *chatNode) error { return b.app.AcceptRequest(a.nodeHex(), "") },
		"personal link":    func(a, b *chatNode) error { b.app.LinkLetter(a.node, false); return nil },
	} {
		t.Run(name, func(t *testing.T) {
			net, a, b := newChatPair(t)
			ctx := context.Background()
			if err := a.app.SetOwnProfile(ctx, "Имя", nil); err != nil {
				t.Fatal(err)
			}
			a.timers.fire()
			a.befriend(t, b)
			if _, err := a.app.ChatSend(ctx, dm(b.nodeHex()), app.SendReq{Text: "здравствуйте"}); err != nil {
				t.Fatal(err)
			}
			net.run(t)
			if _, _, ok := b.app.ContactProfile(a.nodeHex()); ok {
				t.Fatal("shown before the contact is added")
			}
			if err := add(a, b); err != nil {
				t.Fatal(err)
			}
			if got, _, ok := b.app.ContactProfile(a.nodeHex()); !ok || got != "Имя" {
				t.Fatalf("after adding: %q, %v", got, ok)
			}
		})
	}
}
