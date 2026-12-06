package app_test

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// CHAT-SEARCH-1: the search of the text of the log, at the app layer.
func searchWorld(t *testing.T) (*chatNet, *chatNode, *chatNode) {
	net, a, b := newChatPair(t)
	a.befriend(t, b)
	b.befriend(t, a)
	return net, a, b
}

func TestSearchFindsAcrossChatsWithASnippet(t *testing.T) {
	net, a, b := searchWorld(t)
	ctx := context.Background()
	for _, text := range []string{"Привет, мир", "Ёлка во дворе", "hello World", "ещё привет"} {
		if _, err := a.app.ChatSend(ctx, dm(b.nodeHex()), app.SendReq{Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	net.drain(t)

	p, err := b.app.ChatSearch(ctx, nil, "ПРИВЕТ", "", 10)
	if err != nil || len(p.Hits) != 2 || p.Next != "" {
		t.Fatalf("all chats: %+v %v", p, err)
	}
	if p.Hits[0].Message.Text != "ещё привет" || p.Hits[1].Message.Text != "Привет, мир" {
		t.Fatalf("order (newest first): %q %q", p.Hits[0].Message.Text, p.Hits[1].Message.Text)
	}
	h := p.Hits[1]
	if h.Ref != dm(a.nodeHex()) || h.Snippet == "" || len(h.Marks) != 1 || string([]rune(h.Snippet)[h.Marks[0][0]:h.Marks[0][1]]) != "Привет" {
		t.Fatalf("hit %+v", h)
	}
	one, err := b.app.ChatSearch(ctx, &app.ChatRef{Kind: "dm", ID: a.nodeHex()}, "елка", "", 10)
	if err != nil || len(one.Hits) != 1 || one.Hits[0].Message.Text != "Ёлка во дворе" {
		t.Fatalf("one chat, ё/е: %+v %v", one, err)
	}
	none, err := b.app.ChatSearch(ctx, nil, "нетакого", "", 10)
	if err != nil || len(none.Hits) != 0 || none.Next != "" {
		t.Fatalf("nothing: %+v %v", none, err)
	}
}

func TestSearchPagesWalkEveryHitOnce(t *testing.T) {
	net, a, b := searchWorld(t)
	ctx := context.Background()
	for i := 0; i < 7; i++ {
		if _, err := a.app.ChatSend(ctx, dm(b.nodeHex()), app.SendReq{Text: "слово номер"}); err != nil {
			t.Fatal(err)
		}
	}
	net.drain(t)
	seen := map[string]bool{}
	cursor := ""
	for i := 0; i < 20; i++ {
		p, err := b.app.ChatSearch(ctx, nil, "слово", cursor, 3)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Hits) > 3 {
			t.Fatalf("a page of %d", len(p.Hits))
		}
		for _, h := range p.Hits {
			if seen[h.Message.ID] {
				t.Fatalf("%s twice", h.Message.ID)
			}
			seen[h.Message.ID] = true
		}
		if p.Next == "" {
			break
		}
		cursor = p.Next
	}
	if len(seen) != 7 {
		t.Fatalf("found %d of 7", len(seen))
	}
}

func TestSearchSeesTheLastEditAndNotWhatWasDeleted(t *testing.T) {
	net, a, b := searchWorld(t)
	ctx := context.Background()
	m1, _ := a.app.ChatSend(ctx, dm(b.nodeHex()), app.SendReq{Text: "старый текст"})
	m2, _ := a.app.ChatSend(ctx, dm(b.nodeHex()), app.SendReq{Text: "секретное слово"})
	net.drain(t)
	if err := a.app.ChatEdit(ctx, dm(b.nodeHex()), m1.ID, "новый текст"); err != nil {
		t.Fatal(err)
	}
	if err := a.app.ChatDelete(ctx, dm(b.nodeHex()), m2.ID); err != nil {
		t.Fatal(err)
	}
	net.drain(t)
	for q, want := range map[string]int{"старый": 0, "новый": 1, "секретное": 0} {
		p, err := b.app.ChatSearch(ctx, nil, q, "", 10)
		if err != nil || len(p.Hits) != want {
			t.Fatalf("%q: %d hits, %v (want %d)", q, len(p.Hits), err, want)
		}
	}
}

func TestSearchOfAChatThatIsNotThereIsRefusedAndLeavesNoTrace(t *testing.T) {
	net, a, b := searchWorld(t)
	ctx := context.Background()
	if _, err := a.app.ChatSend(ctx, dm(b.nodeHex()), app.SendReq{Text: "привет"}); err != nil {
		t.Fatal(err)
	}
	net.drain(t)
	if _, err := b.app.ChatSearch(ctx, &app.ChatRef{Kind: "group", ID: "nobody"}, "привет", "", 10); err == nil {
		t.Fatal("a group the user is not in must be refused")
	}
	if p, err := b.app.ChatSearch(ctx, nil, "", "", 10); err != nil || len(p.Hits) != 0 {
		t.Fatalf("an empty query finds nothing: %+v %v", p, err)
	}
	before, _ := b.app.ChatHistory(ctx, dm(a.nodeHex()), "", 50)
	for i := 0; i < 3; i++ {
		b.app.ChatSearch(ctx, nil, "привет", "", 10)
	}
	after, _ := b.app.ChatHistory(ctx, dm(a.nodeHex()), "", 50)
	if len(before.Messages) != len(after.Messages) {
		t.Fatal("a search wrote into the log")
	}
}

// In a group every member reads every text channel (rights only limit writing), so what a search must leave out is
// a group the user is not in, a channel that was removed and a room that is only for voice.
func TestSearchLeavesOutARemovedChannelAndAVoiceRoom(t *testing.T) {
	w, ns, g := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	news, err := alice.app.GroupChannelSave(ctx, g, convlog.ChannelSpec{Name: "новости"})
	if err != nil {
		t.Fatal(err)
	}
	room, err := alice.app.GroupChannelSave(ctx, g, convlog.ChannelSpec{Name: "комната", Voice: true})
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	for _, ch := range []string{"", news.ID} {
		if _, err := alice.app.ChatSend(ctx, gref(g, ch), app.SendReq{Text: "ёлка в " + ch}); err != nil {
			t.Fatal(err)
		}
	}
	w.drain()
	all, err := bob.app.ChatSearch(ctx, nil, "елка", "", 10)
	if err != nil || len(all.Hits) != 2 {
		t.Fatalf("both spaces of the group: %d hits, %v", len(all.Hits), err)
	}
	ref := gref(g, news.ID)
	if one, err := bob.app.ChatSearch(ctx, &ref, "елка", "", 10); err != nil || len(one.Hits) != 1 || one.Hits[0].Ref.Channel != news.ID {
		t.Fatalf("one channel: %+v %v", one, err)
	}
	vref := gref(g, room.ID)
	if _, err := bob.app.ChatSearch(ctx, &vref, "елка", "", 10); err == nil {
		t.Fatal("a voice room has no text to search")
	}
	if err := alice.app.GroupChannelRemove(ctx, g, news.ID); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if left, err := bob.app.ChatSearch(ctx, nil, "елка", "", 10); err != nil || len(left.Hits) != 1 || left.Hits[0].Ref.Channel != "" {
		t.Fatalf("a removed channel is not searched: %+v %v", left, err)
	}
	if _, err := bob.app.ChatSearch(ctx, &ref, "елка", "", 10); err == nil {
		t.Fatal("a removed channel refuses a search of it")
	}
}
