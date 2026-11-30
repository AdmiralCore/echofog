package app_test

import (
	"context"
	"errors"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// strangerWrites gives b one message request: a has b in its contacts, b does not have a.
func strangerWrites(t *testing.T) (*chatNet, *chatNode, *chatNode) {
	t.Helper()
	net, a, b := newChatPair(t)
	a.befriend(t, b)
	if _, err := a.app.ChatSend(context.Background(), dm(b.nodeHex()), app.SendReq{Text: "здравствуйте"}); err != nil {
		t.Fatalf("ChatSend: %v", err)
	}
	net.drain(t)
	return net, a, b
}

func TestRequestsListTheStrangersWhoWrote(t *testing.T) {
	_, a, b := strangerWrites(t)

	reqs, err := b.app.Requests()
	if err != nil || len(reqs) != 1 || reqs[0].Ref != dm(a.nodeHex()) || !reqs[0].Request || reqs[0].Last == nil {
		t.Fatalf("requests at b: %+v, %v", reqs, err)
	}
	// the sender has the other side in its contacts: nothing waits there
	if own, err := a.app.Requests(); err != nil || len(own) != 0 {
		t.Fatalf("requests at a: %+v, %v", own, err)
	}
}

func TestAChatNobodyWroteInIsNoRequest(t *testing.T) {
	_, a, b := newChatPair(t)
	if _, err := b.app.ChatHistory(context.Background(), dm(a.nodeHex()), "", 20); err != nil {
		t.Fatalf("ChatHistory: %v", err)
	}
	if reqs, err := b.app.Requests(); err != nil || len(reqs) != 0 {
		t.Fatalf("an opened chat without messages: %+v, %v", reqs, err)
	}
	if list, err := b.app.Conversations(); err != nil || len(list) != 1 || list[0].Asks {
		t.Fatalf("it asks for nothing: %+v, %v", list, err)
	}
}

func TestAcceptRequestMakesTheStrangerAContactAndAllowsTheAnswer(t *testing.T) {
	net, a, b := strangerWrites(t)
	ctx := context.Background()
	if _, err := b.app.ChatSend(ctx, dm(a.nodeHex()), app.SendReq{Text: "рано"}); !errors.Is(err, app.ErrNoContact) {
		t.Fatalf("an answer before accepting: %v", err)
	}

	if err := b.app.AcceptRequest(a.nodeHex(), "  Имя  "); err != nil {
		t.Fatalf("AcceptRequest: %v", err)
	}
	cs, err := b.app.Contacts()
	if err != nil || len(cs) != 1 || cs[0].Node != a.nodeHex() || cs[0].Alias != "Имя" || cs[0].Blocked {
		t.Fatalf("contacts: %+v, %v", cs, err)
	}
	if reqs, _ := b.app.Requests(); len(reqs) != 0 {
		t.Fatalf("still a request: %+v", reqs)
	}
	if _, err := b.app.ChatSend(ctx, dm(a.nodeHex()), app.SendReq{Text: "ответ"}); err != nil {
		t.Fatalf("the answer: %v", err)
	}
	net.drain(t)
	page, err := a.app.ChatHistory(ctx, dm(b.nodeHex()), "", 20)
	if err != nil || len(page.Messages) != 2 {
		t.Fatalf("history at a: %+v, %v", page, err)
	}
}

func TestAcceptRequestWithoutANameGivesTheDefaultOne(t *testing.T) {
	_, a, b := strangerWrites(t)
	if err := b.app.AcceptRequest(a.nodeHex(), ""); err != nil {
		t.Fatalf("AcceptRequest: %v", err)
	}
	cs, _ := b.app.Contacts()
	if len(cs) != 1 || cs[0].Alias != "Контакт "+a.nodeHex()[:6] {
		t.Fatalf("contacts: %+v", cs)
	}
}

// Accepting adds a contact only for somebody who has written: it is not a way to add any node ID.
func TestAcceptRequestAddsNobodyWhoDidNotWrite(t *testing.T) {
	_, _, b := newChatPair(t)
	other := "ab" + b.nodeHex()[2:]
	for _, node := range []string{other, b.nodeHex(), "not-a-node", ""} {
		if err := b.app.AcceptRequest(node, "x"); !errors.Is(err, app.ErrNoContact) {
			t.Fatalf("AcceptRequest(%q): %v", node, err)
		}
	}
	if cs, _ := b.app.Contacts(); len(cs) != 0 {
		t.Fatalf("contacts: %+v", cs)
	}
}

func TestAcceptRequestRefusesABadName(t *testing.T) {
	_, a, b := strangerWrites(t)
	if err := b.app.AcceptRequest(a.nodeHex(), "a\x00b"); !errors.Is(err, app.ErrAlias) {
		t.Fatalf("AcceptRequest: %v", err)
	}
	if cs, _ := b.app.Contacts(); len(cs) != 0 {
		t.Fatalf("contacts: %+v", cs)
	}
}

func TestDismissRequestForgetsTheChatUntilTheStrangerWritesAgain(t *testing.T) {
	net, a, b := strangerWrites(t)
	if err := b.app.DismissRequest(a.nodeHex()); err != nil {
		t.Fatalf("DismissRequest: %v", err)
	}
	if list, err := b.app.Conversations(); err != nil || len(list) != 0 {
		t.Fatalf("conversations after dismissing: %+v, %v", list, err)
	}
	if cs, _ := b.app.Contacts(); len(cs) != 0 {
		t.Fatalf("dismissing made a contact or a block: %+v", cs)
	}
	if _, err := a.app.ChatSend(context.Background(), dm(b.nodeHex()), app.SendReq{Text: "ещё раз"}); err != nil {
		t.Fatal(err)
	}
	net.drain(t)
	if reqs, err := b.app.Requests(); err != nil || len(reqs) != 1 {
		t.Fatalf("requests after a new message: %+v, %v", reqs, err)
	}
}

// Dismissing is for strangers: the chat with a contact is never removed by it.
func TestDismissRequestLeavesAContactsChat(t *testing.T) {
	net, a, b := newChatPair(t)
	a.befriend(t, b)
	b.befriend(t, a)
	if _, err := a.app.ChatSend(context.Background(), dm(b.nodeHex()), app.SendReq{Text: "привет"}); err != nil {
		t.Fatal(err)
	}
	net.drain(t)
	if err := b.app.DismissRequest(a.nodeHex()); !errors.Is(err, app.ErrNoContact) {
		t.Fatalf("DismissRequest of a contact: %v", err)
	}
	if list, _ := b.app.Conversations(); len(list) != 1 {
		t.Fatalf("the chat is gone: %+v", list)
	}
}

// A chat with somebody who was a contact, or one that holds only own messages, is no request: removing
// it would erase the numbering of the own events, and the next messages would repeat it.
func TestAFormerContactsChatIsNoRequestAndIsNotRemoved(t *testing.T) {
	net, a, b := newChatPair(t)
	a.befriend(t, b)
	b.befriend(t, a)
	ctx := context.Background()
	for _, c := range []struct {
		from *chatNode
		to   *chatNode
	}{{a, b}, {b, a}} {
		if _, err := c.from.app.ChatSend(ctx, dm(c.to.nodeHex()), app.SendReq{Text: "было"}); err != nil {
			t.Fatal(err)
		}
		net.drain(t)
	}
	if err := b.app.DeleteContact(a.nodeHex()); err != nil {
		t.Fatal(err)
	}

	if reqs, err := b.app.Requests(); err != nil || len(reqs) != 0 {
		t.Fatalf("requests: %+v, %v", reqs, err)
	}
	list, err := b.app.Conversations()
	if err != nil || len(list) != 1 || !list[0].Request || list[0].Asks {
		t.Fatalf("a stranger's chat that asks for nothing: %+v, %v", list, err)
	}
	if err := b.app.DismissRequest(a.nodeHex()); !errors.Is(err, app.ErrNoContact) {
		t.Fatalf("DismissRequest: %v", err)
	}
	if page, err := b.app.ChatHistory(ctx, dm(a.nodeHex()), "", 20); err != nil || len(page.Messages) != 2 {
		t.Fatalf("the history is kept: %+v, %v", page, err)
	}
}

func TestOwnMessagesAloneAreNoRequest(t *testing.T) {
	_, a, b := newChatPair(t)
	a.befriend(t, b)
	if _, err := a.app.ChatSend(context.Background(), dm(b.nodeHex()), app.SendReq{Text: "без ответа"}); err != nil {
		t.Fatal(err)
	}
	if err := a.app.DeleteContact(b.nodeHex()); err != nil {
		t.Fatal(err)
	}
	if reqs, err := a.app.Requests(); err != nil || len(reqs) != 0 {
		t.Fatalf("requests: %+v, %v", reqs, err)
	}
	if err := a.app.DismissRequest(b.nodeHex()); !errors.Is(err, app.ErrNoContact) {
		t.Fatalf("DismissRequest: %v", err)
	}
}

// A contact record that cannot be read may be a blocked one: it is not offered as a request.
func TestADamagedContactRecordIsNoRequest(t *testing.T) {
	_, a, b := strangerWrites(t)
	if err := b.rig.kv.Put([]byte("c/"+a.nodeHex()), []byte("{damaged")); err != nil {
		t.Fatal(err)
	}
	if reqs, err := b.app.Requests(); err != nil || len(reqs) != 0 {
		t.Fatalf("requests: %+v, %v", reqs, err)
	}
	if err := b.app.DismissRequest(a.nodeHex()); !errors.Is(err, app.ErrNoContact) {
		t.Fatalf("DismissRequest: %v", err)
	}
}
