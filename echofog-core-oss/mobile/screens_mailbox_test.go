package mobile

import (
	"context"
	"encoding/hex"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// What was written to a phone whose process was gone waits in its mailbox on its anchor. The process a
// scheduled job starts, suspended and with no session, brings it by one call of FetchOnce: the anchors and
// the queues are kept in the profile.
func TestAFetchByCallBringsWhatWaitedInTheMailbox(t *testing.T) {
	settle := fetchSettle
	fetchSettle = 0
	defer func() { fetchSettle = settle }()
	_, line := entryHost(t) // the anchor of both
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()

	friend, err := open(config{DataDir: t.TempDir(), Platform: "desktop", Ephemeral: true}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(friend.close)
	if err := friend.start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := friend.setCountry("de"); err != nil {
		t.Fatal(err)
	}
	if joined, err := friend.joinEntry(ctx, line); err != nil || !joined {
		t.Fatalf("the friend did not join: %v, %v", joined, err)
	}

	dir, ss := t.TempDir(), &xorStore{}
	startApp(t, dir, newAppCallbacks(), ss, "")
	t.Cleanup(func() { _ = Stop() })
	must[any](t, "SetCountry", "de")
	must[any](t, "AddBootstrapNode", line)
	self := call(t, "self", "{}")["node"].(string)
	var own, theirs string
	eventually(t, "both have a contact link", func() bool {
		own, _ = must[map[string]any](t, "GetAccessStatus")["link"].(string)
		l, err := friend.app.ContactLink(ctx)
		if err == nil {
			theirs = l.URL
		}
		return strings.HasPrefix(own, "echofog://") && strings.HasPrefix(theirs, "echofog://")
	})
	n := friend.account.NodeID()
	friendHex := hex.EncodeToString(n[:])
	must[any](t, "AddContactByKey", theirs, "Друг")
	if _, err := friend.app.AddByLink(ctx, own); err != nil {
		t.Fatal(err)
	}

	phone := map[string]string{"kind": "dm", "id": friendHex}
	there := app.ChatRef{Kind: app.KindDM, ID: self}
	stateThere := func(text string) string {
		p, err := friend.app.ChatHistory(ctx, there, "", 50)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range p.Messages {
			if m.Text == text {
				return m.State
			}
		}
		return ""
	}
	onPhone := func(text string) bool {
		return slices.ContainsFunc(must[pageView](t, "ChatHistory", phone, "", 50).Messages, func(m msgView) bool { return m.Text == text })
	}
	// both write once, so that each has the other's queues
	if _, err := friend.app.ChatSend(ctx, there, app.SendReq{Text: "первое"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the first arrives", func() bool { return onPhone("первое") })
	must[msgView](t, "ChatSend", phone, map[string]string{"text": "ответ"})
	eventually(t, "the answer arrives", func() bool {
		page, err := friend.app.ChatHistory(ctx, there, "", 50)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(page.Messages, func(m convlog.Message) bool { return !m.Mine && m.Text == "ответ" })
	})
	eventually(t, "the first is delivered", func() bool { return stateThere("первое") == app.StateDelivered })

	// the address of the phone's queue goes to the friend in letters of its own, and nothing public tells
	// that it arrived: a phone that stops sooner is not written to by its mailbox
	time.Sleep(15 * time.Second)
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	const waiting = "пока телефона нет"
	if _, err := friend.app.ChatSend(ctx, there, app.SendReq{Text: waiting}); err != nil {
		t.Fatal(err)
	}
	state := ""
	for end := time.Now().Add(45 * time.Second); time.Now().Before(end) && state != app.StateRelayed; time.Sleep(200 * time.Millisecond) {
		state = stateThere(waiting)
	}
	if state != app.StateRelayed {
		t.Fatalf("the letter does not lie on the anchor: %q", state)
	}

	cb := newAppCallbacks()
	startApp(t, dir, cb, ss, `,"background":"suspended"`)
	if onPhone(waiting) {
		t.Fatal("the letter came before the fetch")
	}
	if err := FetchOnce(40); err != nil {
		t.Fatalf("FetchOnce: %v", err)
	}
	if !onPhone(waiting) {
		t.Fatal("the fetch returned without the letter that waited in the mailbox")
	}
	eventually(t, "the app is told of a new message", func() bool { return slices.ContainsFunc(cb.all(), isNewMessage) })
}
