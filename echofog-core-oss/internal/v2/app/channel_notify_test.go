package app_test

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// CHANNEL-UNREAD-NOTIFY-1: a channel tells the user as its own rule says; without one it takes its category's,
// then the space's; the rule is local to the device.
func TestAChannelInheritsItsRuleFromCategoryAndSpace(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if _, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: "work", Name: "Работа", Category: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: "dev", Name: "dev", Parent: "work"}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	dev, space, cat := gref(id, "dev"), gref(id, "*"), gref(id, "work")
	alertAfter := func() string {
		m := send(t, alice, dev, "новость")
		w.drain()
		got, err := bob.app.ChatMessage(ctx, dev, m.ID)
		if err != nil {
			t.Fatal(err)
		}
		return bob.app.ChatAlert(got)
	}
	for _, r := range []app.ChatRef{dev, cat, space} {
		if m, err := bob.app.ChatNotify(r); err != nil || m != app.NotifyInherit {
			t.Fatalf("a rule nobody set (%s): %q, %v", r.Channel, m, err)
		}
	}
	if a := alertAfter(); a != app.AlertQuiet {
		t.Fatalf("no rule anywhere: %s", a)
	}
	// the space says "only when named": the channel without a rule of its own follows
	if err := bob.app.SetChatNotify(space, app.NotifyMentions); err != nil {
		t.Fatal(err)
	}
	if a := alertAfter(); a != app.AlertNone {
		t.Fatalf("the space says mentions: %s", a)
	}
	// the category says "all": it is nearer than the space
	if err := bob.app.SetChatNotify(cat, app.NotifyAll); err != nil {
		t.Fatal(err)
	}
	if m, _ := bob.app.ChatNotify(cat); m != app.NotifyAll {
		t.Fatalf("the category's own rule: %q", m)
	}
	if a := alertAfter(); a != app.AlertQuiet {
		t.Fatalf("the category says all: %s", a)
	}
	// the channel's own rule is the nearest
	if err := bob.app.SetChatNotify(dev, app.NotifyNone); err != nil {
		t.Fatal(err)
	}
	if a := alertAfter(); a != app.AlertNone {
		t.Fatalf("the channel says none: %s", a)
	}
	// being named is always heard
	named, _ := alice.app.ChatSend(ctx, dev, app.SendReq{Text: "эй", Mentions: []string{bob.nodeHex()}})
	w.drain()
	got, _ := bob.app.ChatMessage(ctx, dev, named.ID)
	if a := bob.app.ChatAlert(got); a != app.AlertLoud {
		t.Fatalf("named under the rule none: %s", a)
	}
	// "inherit" takes the channel's rule away: the category's is back
	if err := bob.app.SetChatNotify(dev, app.NotifyInherit); err != nil {
		t.Fatal(err)
	}
	if m, _ := bob.app.ChatNotify(dev); m != app.NotifyInherit {
		t.Fatalf("after inherit: %q", m)
	}
	if a := alertAfter(); a != app.AlertQuiet {
		t.Fatalf("back to the category: %s", a)
	}
	// an explicit "all" in a channel beats a space that says mentions, and it is not the same as none
	_ = bob.app.SetChatNotify(cat, app.NotifyInherit)
	_ = bob.app.SetChatNotify(dev, app.NotifyAll)
	if a := alertAfter(); a != app.AlertQuiet {
		t.Fatalf("explicit all under a space that says mentions: %s", a)
	}
	// the rules are this device's
	if m, _ := alice.app.ChatNotify(space); m != app.NotifyInherit {
		t.Fatalf("another device's rule moved: %q", m)
	}
	if err := bob.app.SetChatNotify(gref(id, "no such channel!"), app.NotifyNone); err == nil {
		t.Fatal("a rule for a channel that cannot exist")
	}
}

// The space in the list carries the sum: the unread messages and those that name the reader, in every channel.
func TestTheSpaceCountsTheMentionsOfEveryChannel(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if _, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: "dev", Name: "dev"}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	named, err := bob.app.ChatSend(ctx, gref(id, "dev"), app.SendReq{Text: "тебе", Mentions: []string{alice.nodeHex()}})
	if err != nil {
		t.Fatal(err)
	}
	send(t, bob, gref(id, ""), "просто")
	w.drain()
	row := func() app.ConvEntry {
		list, err := alice.app.Conversations()
		if err != nil || len(list) != 1 {
			t.Fatalf("the list: %+v, %v", list, err)
		}
		return list[0]
	}
	if r := row(); r.Unread != 2 || r.Mentions != 1 {
		t.Fatalf("the sum over the channels: unread %d, mentions %d, want 2 and 1", r.Unread, r.Mentions)
	}
	if err := alice.app.ChatMarkRead(ctx, gref(id, "dev"), named.ID); err != nil {
		t.Fatal(err)
	}
	if r := row(); r.Unread != 1 || r.Mentions != 0 {
		t.Fatalf("after reading the channel: unread %d, mentions %d, want 1 and 0", r.Unread, r.Mentions)
	}
}

// The counters and the rules are kept: an app started again over the same stores shows the same unread and
// mentions, the same read mark and the same rules of this device.
func TestTheCountersAndTheRulesSurviveARestart(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if _, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: "dev", Name: "dev"}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if _, err := alice.app.ChatSend(ctx, gref(id, "dev"), app.SendReq{Text: "тебе", Mentions: []string{bob.nodeHex()}}); err != nil {
		t.Fatal(err)
	}
	read := send(t, alice, gref(id, ""), "прочитано")
	send(t, alice, gref(id, "dev"), "ещё")
	w.drain()
	if err := bob.app.ChatMarkRead(ctx, gref(id, ""), read.ID); err != nil {
		t.Fatal(err)
	}
	if err := bob.app.SetChatNotify(gref(id, "*"), app.NotifyMentions); err != nil {
		t.Fatal(err)
	}
	if err := bob.app.SetChatNotify(gref(id, "dev"), app.NotifyAll); err != nil {
		t.Fatal(err)
	}
	row := func(a *app.App) app.ConvEntry {
		list, err := a.Conversations()
		if err != nil || len(list) != 1 {
			t.Fatalf("the list: %+v, %v", list, err)
		}
		return list[0]
	}
	before := row(bob.app)
	if before.Unread != 2 || before.Mentions != 1 {
		t.Fatalf("before: unread %d, mentions %d, want 2 and 1", before.Unread, before.Mentions)
	}
	again, _ := bob.restart(t)
	if err := again.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if got := row(again); got.Unread != before.Unread || got.Mentions != before.Mentions {
		t.Fatalf("after the restart: unread %d, mentions %d, want %d and %d", got.Unread, got.Mentions, before.Unread, before.Mentions)
	}
	st, err := again.GroupChannelStats(id)
	if err != nil {
		t.Fatal(err)
	}
	if dev := st["dev"]; dev.Unread != 2 || dev.Mentions != 1 {
		t.Fatalf("the channel after the restart: %+v", st)
	}
	for ch, want := range map[string]string{"*": app.NotifyMentions, "dev": app.NotifyAll, "": app.NotifyInherit} {
		if m, err := again.ChatNotify(gref(id, ch)); err != nil || m != want {
			t.Fatalf("the rule of %q after the restart: %q, %v, want %q", ch, m, err, want)
		}
	}
}
