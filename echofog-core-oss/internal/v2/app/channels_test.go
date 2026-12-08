package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// A channel or a category may come from the window with no id at all: the core mints one, the way
// the protocol-1 backend does, and puts a new one at the end of its kind. A channel that exists
// keeps its kind, and parameters that cannot be used are a channel error — not the invitation one,
// which speaks about terms and entries and used to be what a manager saw when a channel failed.
func TestChannelsCreatedWithoutAnID(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if _, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: "news", Name: "Новости"}); err != nil {
		t.Fatalf("named channel: %v", err)
	}
	valid := func(name, ch string) {
		t.Helper()
		if ch == "" || len(ch) > 32 {
			t.Fatalf("%s: id %q", name, ch)
		}
		for _, r := range ch {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
				t.Fatalf("%s: id %q is not made of a-z0-9", name, ch)
			}
		}
	}

	text, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{Name: "Обсуждение"})
	if err != nil {
		t.Fatalf("a text channel without an id: %v", err)
	}
	valid("text", text.ID)
	if text.Position != 1 {
		t.Fatalf("the new text channel is at %d, want the end (1)", text.Position)
	}
	room, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{Name: "Комната", Voice: true})
	if err != nil {
		t.Fatalf("a voice room without an id: %v", err)
	}
	valid("room", room.ID)
	if !room.Voice {
		t.Fatalf("the room is no room: %+v", room)
	}
	// a category that comes with the flags of a room is still a category and sits in none
	cat, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{Name: "Текст", Category: true, Voice: true, Parent: "news", ReadOnly: true, SlowSecs: 60})
	if err != nil {
		t.Fatalf("a category without an id: %v", err)
	}
	valid("category", cat.ID)
	if !cat.Category || cat.Voice || cat.Parent != "" || cat.ReadOnly || cat.SlowSecs != 0 {
		t.Fatalf("a category is no room, sits in none and is not read-only: %+v", cat)
	}
	if text.ID == room.ID || text.ID == cat.ID || room.ID == cat.ID {
		t.Fatalf("the minted ids collide: %q %q %q", text.ID, room.ID, cat.ID)
	}

	// a save that sends the flags of another kind does not turn the channel into it
	back, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: text.ID, Name: "Обсуждение", Voice: true, Category: true})
	if err != nil {
		t.Fatalf("re-save of the text channel: %v", err)
	}
	if back.Voice || back.Category || back.ID != text.ID {
		t.Fatalf("a text channel turned into %+v", back)
	}

	// the other member sees all of them, and a channel can be written in by the id the core gave
	w.drain()
	chans, err := bob.app.GroupChannels(id)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]convlog.Channel{}
	for _, ch := range chans {
		seen[ch.ID] = ch
	}
	for _, want := range []string{"news", text.ID, room.ID, cat.ID} {
		if _, ok := seen[want]; !ok {
			t.Fatalf("bob does not see %q: %+v", want, chans)
		}
	}
	if _, err := alice.app.ChatSend(ctx, gref(id, text.ID), app.SendReq{Text: "привет"}); err != nil {
		t.Fatalf("write in the minted channel: %v", err)
	}

	// a name that cannot be used is the channel error, and its text does not talk about invitations
	bad := convlog.ChannelSpec{Name: strings.Repeat("я", 65)}
	if _, err := alice.app.GroupChannelSave(ctx, id, bad); !errors.Is(err, app.ErrChannelRequest) {
		t.Fatalf("a 65-character name: %v, want ErrChannelRequest", err)
	}
	if msg := app.UserMessage(app.ErrChannelRequest); strings.Contains(msg, "вход") || !strings.Contains(msg, "канал") {
		t.Fatalf("the channel error reads %q", msg)
	}
}

// A new channel goes after every live channel of its kind, not after how many there are: once the
// first three are removed, the removed ones leave gaps in the positions, and the new one is still
// the last of the text channels.
func TestNewChannelGoesLastAfterRemovals(t *testing.T) {
	_, ns, id := team(t, 2)
	alice := ns[0]
	ctx := context.Background()
	var made []convlog.Channel
	for i := 0; i < 5; i++ {
		ch, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{Name: "ch" + string(rune('0'+i))})
		if err != nil {
			t.Fatalf("channel %d: %v", i, err)
		}
		made = append(made, ch)
	}
	for _, ch := range made[:3] {
		if err := alice.app.GroupChannelRemove(ctx, id, ch.ID); err != nil {
			t.Fatalf("remove %s: %v", ch.ID, err)
		}
	}
	added, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{Name: "new"})
	if err != nil {
		t.Fatalf("new channel: %v", err)
	}
	live, err := alice.app.GroupChannels(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range live {
		if !ch.Voice && !ch.Category && ch.ID != added.ID && ch.Position >= added.Position {
			t.Fatalf("the new channel is at %d, not after %q at %d: %+v", added.Position, ch.Name, ch.Position, live)
		}
	}
}

// A channel name or topic is sent as one line of text: a line break or a control character is a
// channel error when the core saves it, before anything is written. The limits are in bytes, so
// the channel error speaks of bytes, not of letters.
func TestChannelNameAndTopicAreOneLineWithoutControls(t *testing.T) {
	_, ns, id := team(t, 2)
	alice := ns[0]
	ctx := context.Background()
	for _, bad := range []convlog.ChannelSpec{
		{Name: "a\nb"},
		{Name: "a\x01b"},
		{Name: "a\tb"},
		{Name: "ok", Topic: "тема\nвторая"},
	} {
		if _, err := alice.app.GroupChannelSave(ctx, id, bad); !errors.Is(err, app.ErrChannelRequest) {
			t.Fatalf("%q / %q: %v, want ErrChannelRequest", bad.Name, bad.Topic, err)
		}
	}
	if _, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{Name: strings.Repeat("я", 32)}); err != nil {
		t.Fatalf("32 letters (64 bytes): %v", err)
	}
	if _, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{Name: strings.Repeat("я", 33)}); !errors.Is(err, app.ErrChannelRequest) {
		t.Fatalf("33 letters (66 bytes): %v, want ErrChannelRequest", err)
	}
	if msg := app.UserMessage(app.ErrChannelRequest); !strings.Contains(msg, "байт") || strings.Contains(msg, "символ") {
		t.Fatalf("the channel error reads %q, want the limits in bytes", msg)
	}
}
