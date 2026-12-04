package mobile

import (
	"context"
	"encoding/hex"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// E19-PHONE-E29-1: who may write, drafts and forwarding, through the desktop's names.

type privacyView struct {
	Messages string `json:"messages"`
	Calls    string `json:"calls"`
}

type draftView struct {
	Key     string `json:"key"`
	Text    string `json:"text"`
	ReplyID string `json:"replyId"`
}

// The choice of who may write and the drafts are kept in the sealed store of the phone: they are there after a restart.
func TestThePrivacyChoiceAndTheDraftsSurviveARestart(t *testing.T) {
	dir, ss := t.TempDir(), &xorStore{}
	startApp(t, dir, &fakeCallbacks{}, ss, "")
	defer func() { _ = Stop() }()
	if p := must[privacyView](t, "GetPrivacy"); p != (privacyView{"everyone", "contacts"}) {
		t.Fatalf("a fresh phone: %+v", p)
	}
	must[any](t, "SetPrivacy", privacyView{"contacts", "nobody"})
	for _, bad := range []privacyView{{"nobody", "contacts"}, {"", "contacts"}, {"everyone", "all"}} {
		if _, err := page[any](t, "SetPrivacy", bad); err == nil {
			t.Fatalf("%+v was taken", bad)
		}
	}
	key := "d:" + strings.Repeat("ab", 32)
	must[any](t, "ChatDraftPut", draftView{Key: key, Text: "не дописано"})
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	startApp(t, dir, &fakeCallbacks{}, ss, "")
	if p := must[privacyView](t, "GetPrivacy"); p != (privacyView{"contacts", "nobody"}) {
		t.Fatalf("after a restart: %+v", p)
	}
	if d := must[[]draftView](t, "ChatDrafts"); len(d) != 1 || d[0].Key != key || d[0].Text != "не дописано" {
		t.Fatalf("drafts after a restart: %+v", d)
	}
}

// "Only contacts" holds on the phone: a stranger who writes leaves no chat, until the choice is changed back.
func TestOnlyContactsKeepsAStrangerOutOfThePhoneAndForwardingWorks(t *testing.T) {
	host, line := entryHost(t)
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	defer func() { _ = Stop() }()
	must[any](t, "SetCountry", "de")
	must[any](t, "AddBootstrapNode", line)
	self := call(t, "self", "{}")["node"].(string)
	var own string
	eventually(t, "the phone has a contact link", func() bool {
		st := must[map[string]any](t, "GetAccessStatus")
		own, _ = st["link"].(string)
		return strings.HasPrefix(own, "echofog://")
	})
	must[any](t, "SetPrivacy", privacyView{"contacts", "contacts"})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	theirs, err := host.app.ContactLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hostNode := host.account.NodeID()
	hostHex := hex.EncodeToString(hostNode[:])
	// the host can only reach a phone over a session the phone opened: the phone adds it and forgets it again,
	// without a word between them, so it is a stranger
	must[any](t, "AddContactByKey", theirs.URL, "Хозяин")
	must[any](t, "DeleteContact", hostHex)
	if _, err := host.app.AddByLink(ctx, own); err != nil {
		t.Fatal(err)
	}
	theirRef := app.ChatRef{Kind: "dm", ID: self}
	if _, err := host.app.ChatSend(ctx, theirRef, app.SendReq{Text: "от незнакомца"}); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if rows := must[[]rowView](t, "ChatList"); len(rows) != 0 {
			t.Fatalf("a stranger got through: %+v", rows)
		}
	}
	must[any](t, "SetPrivacy", privacyView{"everyone", "contacts"})
	ref := map[string]string{"kind": "dm", "id": hostHex}
	if _, err := host.app.ChatSend(ctx, theirRef, app.SendReq{Text: "ещё раз"}); err != nil {
		t.Fatal(err)
	}
	var got msgView
	eventually(t, "the request of the stranger", func() bool {
		p, err := page[pageView](t, "ChatHistory", ref, "", 20)
		if err != nil {
			return false
		}
		i := slices.IndexFunc(p.Messages, func(m msgView) bool { return m.Text == "ещё раз" })
		if i >= 0 {
			got = p.Messages[i]
		}
		return i >= 0
	})
	must[any](t, "AcceptMessageRequest", ref["id"], "Хозяин")
	copied := must[struct {
		ID       string `json:"id"`
		Text     string `json:"text"`
		Metadata string `json:"metadata"`
	}](t, "ChatForward", ref, got.ID, ref)
	if copied.ID == got.ID || copied.Text != "ещё раз" || !strings.Contains(copied.Metadata, `"fwd"`) {
		t.Fatalf("forwarded: %+v", copied)
	}
}
