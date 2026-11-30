package app_test

import (
	"context"
	"errors"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// A file in a channel in slow mode is a message too: a second file sooner than the term is refused
// the way a message is, and a reply sooner than the term is refused as well (it is a message of the
// same channel). The owner, who may manage the channel, is not held back.
func TestSlowModeHoldsAFileAndAReplyLikeAMessage(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	ch, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{Name: "файлы", SlowSecs: 60})
	if err != nil {
		t.Fatalf("a slow channel: %v", err)
	}
	w.drain()
	ref := gref(id, ch.ID)
	first, _ := writeTemp(t, 1024)
	if _, err := bob.app.SendGroupFile(ctx, id, ch.ID, "", first); err != nil {
		t.Fatalf("the first file: %v", err)
	}
	second, _ := writeTemp(t, 1024)
	_, err = bob.app.SendGroupFile(ctx, id, ch.ID, "", second)
	var se *app.SlowModeError
	if !errors.As(err, &se) {
		t.Fatalf("a second file sooner than 60 s: %v, want a slow-mode refusal", err)
	}
	m, err := alice.app.ChatSend(ctx, ref, app.SendReq{Text: "общий"})
	if err != nil {
		t.Fatalf("the owner's message: %v", err)
	}
	if _, err := bob.app.ChatSend(ctx, ref, app.SendReq{Text: "ответ", ReplyTo: m.ID}); !errors.As(err, &se) {
		t.Fatalf("a reply sooner than 60 s: %v, want a slow-mode refusal", err)
	}
	third, _ := writeTemp(t, 1024)
	if _, err := alice.app.SendGroupFile(ctx, id, ch.ID, "", third); err != nil {
		t.Fatalf("the owner's file in slow mode: %v", err)
	}
}
