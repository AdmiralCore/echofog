package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// A channel in slow mode lets a member write once per its term: a second message sooner is refused
// with the seconds left. Moderators and managers are not held back (the same rule as the v1 backend).
func TestSlowModeRefusesASecondMessageSoonerThanItsTerm(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	ch, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{Name: "медленный", SlowSecs: 60})
	if err != nil {
		t.Fatalf("a slow channel: %v", err)
	}
	w.drain() // bob learns of the channel from the log before he writes in it
	ref := gref(id, ch.ID)
	if _, err := bob.app.ChatSend(ctx, ref, app.SendReq{Text: "раз"}); err != nil {
		t.Fatalf("the first message: %v", err)
	}
	_, err = bob.app.ChatSend(ctx, ref, app.SendReq{Text: "два"})
	var se *app.SlowModeError
	if !errors.As(err, &se) {
		t.Fatalf("the second message sooner than 60 s: %v, want a slow-mode refusal", err)
	}
	if se.Secs < 1 || se.Secs > 60 {
		t.Fatalf("the refusal says %d s left, want 1 to 60", se.Secs)
	}
	if _, err := alice.app.ChatSend(ctx, ref, app.SendReq{Text: "раз"}); err != nil {
		t.Fatalf("the owner in slow mode: %v", err)
	}
	if _, err := alice.app.ChatSend(ctx, ref, app.SendReq{Text: "два"}); err != nil {
		t.Fatalf("the owner's second message is held back: %v", err)
	}
}

// After the term has passed the member may write again.
func TestSlowModeAcceptsAfterItsTerm(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	ch, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{Name: "короткий", SlowSecs: 1})
	if err != nil {
		t.Fatalf("a slow channel: %v", err)
	}
	w.drain() // bob learns of the channel from the log before he writes in it
	ref := gref(id, ch.ID)
	if _, err := bob.app.ChatSend(ctx, ref, app.SendReq{Text: "раз"}); err != nil {
		t.Fatalf("the first message: %v", err)
	}
	w.clk.off.Add(int64(1200 * time.Millisecond)) // the clock of the test moves past the term
	if _, err := bob.app.ChatSend(ctx, ref, app.SendReq{Text: "два"}); err != nil {
		t.Fatalf("the message after the term: %v", err)
	}
}

// The term counts from the member's latest message, not from an older one.
func TestSlowModeCountsFromTheLatestMessage(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	ch, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{Name: "последнее", SlowSecs: 60})
	if err != nil {
		t.Fatalf("a slow channel: %v", err)
	}
	w.drain()
	ref := gref(id, ch.ID)
	if _, err := bob.app.ChatSend(ctx, ref, app.SendReq{Text: "раз"}); err != nil {
		t.Fatalf("the first message: %v", err)
	}
	w.clk.off.Add(int64(61 * time.Second))
	if _, err := bob.app.ChatSend(ctx, ref, app.SendReq{Text: "два"}); err != nil {
		t.Fatalf("the message after the term: %v", err)
	}
	var se *app.SlowModeError
	if _, err := bob.app.ChatSend(ctx, ref, app.SendReq{Text: "три"}); !errors.As(err, &se) {
		t.Fatalf("a message right after the second: %v, want slow mode", err)
	}
}
