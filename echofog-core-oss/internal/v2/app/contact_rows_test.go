package app_test

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// A contact nobody has written to yet is a chat all the same, as on protocol 1: without its row there
// is no way to write the first message.
func TestAContactWithoutMessagesIsInTheChatList(t *testing.T) {
	_, alice, bob := newChatPair(t)
	ctx := context.Background()
	added := alice.befriend(t, bob)
	if err := alice.app.SetAlias(added, "Аня"); err != nil {
		t.Fatal(err)
	}
	list, err := alice.app.Conversations()
	if err != nil || len(list) != 1 {
		t.Fatalf("chats %+v %v", list, err)
	}
	e := list[0]
	if e.Kind != "direct" || e.Ref.Kind != app.KindDM || e.Ref.ID != added || e.PeerID != added || e.Name != "Аня" {
		t.Fatalf("row %+v", e)
	}
	if e.Conv != "" || e.Last != nil || e.LastTS != 0 || e.Unread != 0 || e.Request || e.Asks || e.Blocked {
		t.Fatalf("an empty chat reads as something else: %+v", e)
	}
	// the row opens: an empty page, and the first message goes into this chat
	page, err := alice.app.ChatHistory(ctx, e.Ref, "", 20)
	if err != nil || len(page.Messages) != 0 {
		t.Fatalf("history of an empty chat: %+v %v", page, err)
	}
	if _, err := alice.app.ChatSend(ctx, e.Ref, app.SendReq{Text: "привет"}); err != nil {
		t.Fatal(err)
	}
	list, err = alice.app.Conversations()
	if err != nil || len(list) != 1 || list[0].Ref != e.Ref || list[0].Conv == "" || list[0].Last == nil {
		t.Fatalf("after the first message there is still one chat with this contact: %+v %v", list, err)
	}
}

func TestABlockedOrDeletedContactBringsNoEmptyChat(t *testing.T) {
	_, alice, bob := newChatPair(t)
	added := alice.befriend(t, bob)
	if err := alice.app.Block(added); err != nil {
		t.Fatal(err)
	}
	if list, err := alice.app.Conversations(); err != nil || len(list) != 0 {
		t.Fatalf("a blocked contact: %+v %v", list, err)
	}
	if err := alice.app.Unblock(added); err != nil {
		t.Fatal(err)
	}
	if err := alice.app.DeleteContact(added); err != nil {
		t.Fatal(err)
	}
	if list, err := alice.app.Conversations(); err != nil || len(list) != 0 {
		t.Fatalf("a deleted contact: %+v %v", list, err)
	}
}
