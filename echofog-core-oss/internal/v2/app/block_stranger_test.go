package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

func blockedList(t *testing.T, a *app.App) []app.BlockedEntry {
	t.Helper()
	l, err := a.BlockedList()
	if err != nil {
		t.Fatalf("BlockedList: %v", err)
	}
	return l
}

// A stranger who wrote can be blocked: the request goes, what is sent afterwards is dropped, nobody becomes a
// contact, and lifting the block leaves no record behind.
func TestAStrangerOfARequestCanBeBlocked(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	bob.befriend(t, alice)
	ctx := context.Background()
	send := func(text string) {
		t.Helper()
		if _, err := bob.app.ChatSend(ctx, dmRef(alice), app.SendReq{Text: text}); err != nil {
			t.Fatal(err)
		}
		w.drain()
	}
	send("первое")
	if reqs, err := alice.app.Requests(); err != nil || len(reqs) != 1 {
		t.Fatalf("requests before the block: %+v, %v", reqs, err)
	}
	if err := alice.app.Block(bob.nodeHex()); err != nil {
		t.Fatalf("Block of a stranger: %v", err)
	}
	if !alice.app.IsBlocked(bob.node) || alice.app.IsContact(bob.node) {
		t.Fatalf("blocked=%v contact=%v", alice.app.IsBlocked(bob.node), alice.app.IsContact(bob.node))
	}
	send("после блокировки")
	if got := historyLen(t, alice, dmRef(bob)); got != 1 {
		t.Fatalf("after the block alice has %d messages, want still 1", got)
	}
	if reqs, err := alice.app.Requests(); err != nil || len(reqs) != 0 {
		t.Fatalf("requests of a blocked stranger: %+v, %v", reqs, err)
	}
	if chats, err := alice.app.Conversations(); err != nil || len(chats) != 0 {
		t.Fatalf("chats with a blocked stranger: %+v, %v", chats, err)
	}
	if list, err := alice.app.Contacts(); err != nil || len(list) != 0 {
		t.Fatalf("a block made a contact: %+v, %v", list, err)
	}
	if l := blockedList(t, alice.app); len(l) != 1 || l[0].Node != bob.nodeHex() || l[0].Alias != "" || l[0].At.IsZero() {
		t.Fatalf("blocked: %+v", l)
	}
	if err := alice.app.AcceptRequest(bob.nodeHex(), "x"); err == nil {
		t.Fatal("a blocked stranger was accepted")
	}
	if _, err := alice.app.ChatSend(ctx, dmRef(bob), app.SendReq{Text: "ответ"}); err == nil {
		t.Fatal("a message went to a blocked stranger")
	}
	if err := alice.app.Unblock(bob.nodeHex()); err != nil {
		t.Fatal(err)
	}
	if list, _ := alice.app.Contacts(); len(list) != 0 || len(blockedList(t, alice.app)) != 0 {
		t.Fatalf("after Unblock: contacts %+v, blocked %+v", list, blockedList(t, alice.app))
	}
	if reqs, err := alice.app.Requests(); err != nil || len(reqs) != 1 {
		t.Fatalf("the request after the unblock: %+v, %v", reqs, err)
	}
}

// The mark of a node that is no contact is kept apart: it survives a restart, no way to the node makes it a
// contact, and it takes no place in the contact list.
func TestTheBlockOfAStrangerIsNoContact(t *testing.T) {
	r := newRig(t, app.ModePublic)
	ctx := context.Background()
	const node = "0700000000000000000000000000000000000000000000000000000000000007"
	if err := r.a.Block(strings.ToUpper(node)); err != nil {
		t.Fatalf("Block: %v", err)
	}
	if _, err := r.a.AddByLink(ctx, contactURL); !errors.Is(err, app.ErrBlocked) || len(r.ln.redeemed) != 0 {
		t.Fatalf("a link of a blocked node: %v redeemed=%d", err, len(r.ln.redeemed))
	}
	if err := r.a.SetAlias(node, "x"); err == nil {
		t.Fatal("a blocked node was renamed")
	}
	if err := r.a.Block(node); err != nil {
		t.Fatalf("a second Block: %v", err)
	}
	r.build(t, app.ModePublic)
	if l := blockedList(t, r.a); len(l) != 1 || l[0].Node != node {
		t.Fatalf("after a restart: %+v", l)
	}
	if list, _ := r.a.Contacts(); len(list) != 0 {
		t.Fatalf("contacts: %+v", list)
	}
	if err := r.a.Unblock(node); err != nil {
		t.Fatal(err)
	}
	if err := r.a.Unblock(node); !errors.Is(err, app.ErrNoContact) {
		t.Fatalf("second Unblock: %v", err)
	}
	if _, err := r.a.AddByLink(ctx, contactURL); err != nil {
		t.Fatalf("after Unblock: %v", err)
	}
	if err := r.a.Block("zz"); !errors.Is(err, app.ErrNoContact) {
		t.Fatalf("no node ID: %v", err)
	}
	if err := r.a.Block("0100000000000000000000000000000000000000000000000000000000000001"); err == nil {
		t.Fatal("this node blocked itself")
	}
}

// The date of the list is that of the block, the latest first; a block again keeps the first date.
func TestBlockedListHasTheTimeOfTheBlock(t *testing.T) {
	w := newWireRig(t, 2)
	ctx := context.Background()
	c, err := w.a.AddByLink(ctx, contactURL)
	if err != nil {
		t.Fatal(err)
	}
	w.clk.Advance(time.Hour)
	first := w.clk.Now()
	if err := w.a.Block(c.Node); err != nil {
		t.Fatal(err)
	}
	w.clk.Advance(time.Hour)
	second := w.clk.Now()
	other := strings.Repeat("ab", 32)
	if err := w.a.Block(other); err != nil {
		t.Fatal(err)
	}
	w.clk.Advance(time.Hour)
	if err := w.a.Block(c.Node); err != nil {
		t.Fatal(err)
	}
	if err := w.a.Block(other); err != nil {
		t.Fatal(err)
	}
	l := blockedList(t, w.a)
	if len(l) != 2 || l[0].Node != other || l[0].At.Unix() != second.Unix() || l[1].Node != c.Node || l[1].At.Unix() != first.Unix() || l[1].Alias != c.Alias {
		t.Fatalf("blocked: %+v", l)
	}
	// the list of strangers has the same bound as the contact list
	if err := w.a.Block(strings.Repeat("cd", 32)); err != nil {
		t.Fatal(err)
	}
	if err := w.a.Block(strings.Repeat("ef", 32)); !errors.Is(err, app.ErrTooManyBlocked) {
		t.Fatalf("beyond the bound: %v", err)
	}
	if got := app.UserMessage(app.ErrTooManyBlocked); got == "Не удалось выполнить действие" || got == "" {
		t.Fatalf("no message for the person: %q", got)
	}
}
