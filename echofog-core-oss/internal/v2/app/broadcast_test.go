package app_test

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// A broadcast channel: a member cannot post, can react and comment under a post, and a post forwarded to a chat is a
// card from the channel (its name), not from the admin who typed it.
func TestABroadcastChannelPostsAreForwardedAsFromTheChannel(t *testing.T) {
	w, ns, g1, g2 := two(t)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := alice.app.SetOwnProfile(ctx, "Аня", nil); err != nil {
		t.Fatal(err)
	}
	ch, err := alice.app.GroupChannelSave(ctx, g1, convlog.ChannelSpec{Name: "Вести", Broadcast: true})
	if err != nil || !ch.Broadcast || !ch.ReadOnly {
		t.Fatalf("channel %+v: %v", ch, err)
	}
	w.published()
	src := post(t, w, alice, gref(g1, ch.ID), "новость", "")
	w.drain()

	if _, err := bob.app.ChatSend(ctx, gref(g1, ch.ID), app.SendReq{Text: "свой пост"}); err == nil {
		t.Fatal("a member posted in a broadcast channel")
	}
	if err := bob.app.ChatReact(ctx, gref(g1, ch.ID), src.ID, "👍", true); err != nil {
		t.Fatalf("a member cannot react: %v", err)
	}
	if _, err := bob.app.ChatForward(ctx, gref(g1, ch.ID), src.ID, gref(g2, "")); err != nil {
		t.Fatalf("ChatForward: %v", err)
	}
	w.drain()
	there := lastSaid(t, alice, gref(g2, ""), "новость")
	if from := fromOf(t, there.Metadata); from != "Вести" {
		t.Fatalf("forwarded from %q, want the channel's name", from)
	}
}
