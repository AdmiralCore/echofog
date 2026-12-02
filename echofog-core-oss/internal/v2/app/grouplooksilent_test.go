package app_test

import (
	"bytes"
	"context"
	"testing"
)

// The media of a look is a service message: a member's unread count and the last message of the chat stay as
// they were, and the file still reaches the member through the files of the group.
func TestGroupLookFileMessageCountsNowhere(t *testing.T) {
	w, ns, id := team(t, 3)
	ctx := context.Background()
	send(t, ns[0], gref(id, ""), "настоящее сообщение")
	w.drain()
	state := func(n *gNode) (int, string) {
		st, err := n.app.GroupChannelStats(id)
		if err != nil {
			t.Fatal(err)
		}
		m := st[""]
		if m.Last == nil {
			t.Fatalf("no last message: %+v", m)
		}
		return m.Unread, m.Last.Text
	}
	u1, l1 := state(ns[1])
	if u1 != 1 || l1 != "настоящее сообщение" {
		t.Fatalf("the stand: %d %q", u1, l1)
	}
	settle(t, ns)
	data := pngBytes(5000)
	fid := lookWithFile(t, w, ns[0], id, data)
	for i := 1; i <= 2; i++ {
		if u, l := state(ns[i]); u != u1 || l != l1 {
			t.Errorf("member %d: unread %d, last %q after the media of the look", i, u, l)
		}
	}
	if _, err := ns[1].app.GetGroupLookFile(ctx, id, fid); err != nil {
		t.Fatal(err)
	}
	until(t, "the file to arrive", func() bool {
		b, err := ns[1].app.GetGroupLookFile(ctx, id, fid)
		return err == nil && bytes.Equal(b, data)
	})
	// the message is in the history with the mark, for a screen that hides it by the mark
	page, err := ns[1].app.ChatHistory(ctx, gref(id, ""), "", 50)
	if err != nil {
		t.Fatal(err)
	}
	marked := 0
	for _, m := range page.Messages {
		if m.Silent {
			marked++
		}
	}
	if marked != 1 {
		t.Errorf("%d messages carry the mark, want 1", marked)
	}
}
