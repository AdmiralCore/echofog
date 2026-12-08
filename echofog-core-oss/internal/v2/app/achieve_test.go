package app_test

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/achieve"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// TestChatAchievementsCountsTheSignedLog drives the real two-node engine: a message sent over
// chat/2 becomes a signed event, and the app counts it without any network call for the count.
func TestChatAchievementsCountsTheSignedLog(t *testing.T) {
	net, a, b := newChatPair(t)
	a.befriend(t, b)
	ctx := context.Background()
	if _, err := a.app.ChatSend(ctx, dm(b.nodeHex()), app.SendReq{Text: "hello"}); err != nil {
		t.Fatalf("ChatSend: %v", err)
	}
	net.drain(t)

	items, err := a.app.ChatAchievements(false)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]achieve.Item{}
	for _, it := range items {
		byID[it.ID] = it
	}
	if byID[achieve.IDMessages1000].Progress != 1 {
		t.Fatalf("one signed message counts once: %+v", byID[achieve.IDMessages1000])
	}
	if len(items) != 6 {
		t.Fatalf("six definitions, got %d", len(items))
	}

	// the same log, counted again: the same answer, not double
	again, err := a.app.ChatAchievements(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != len(items) || again[0].Progress != items[0].Progress {
		t.Fatalf("a recompute changed: %+v vs %+v", again, items)
	}

	// the switch drops the personal items and leaves the shared ones
	hidden, err := a.app.ChatAchievements(true)
	if err != nil {
		t.Fatal(err)
	}
	if len(hidden) != 3 {
		t.Fatalf("only shared items stay, got %d", len(hidden))
	}
	for _, it := range hidden {
		if it.Kind != achieve.KindShared {
			t.Fatalf("a personal item survived the switch: %+v", it)
		}
	}
}
