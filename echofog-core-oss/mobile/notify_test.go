package mobile

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/api/v2api"
)

type fakeActions struct {
	ref  v2api.ChatRef
	req  v2api.SendRequest
	read string
}

func (f *fakeActions) ChatSend(ref v2api.ChatRef, req v2api.SendRequest) (v2api.ChatMessage, error) {
	f.ref, f.req = ref, req
	return v2api.ChatMessage{}, nil
}

func (f *fakeActions) ChatMarkRead(ref v2api.ChatRef, id string) error {
	f.ref, f.read = ref, id
	return nil
}

// PHONE-NOTIFY-REPLY-1: an answer from a notification goes into the chat it is about, "read" marks it
// up to the message, and the names and the text are in the event only when the user chose them.
func TestAReplyFromANotificationGoesIntoItsChat(t *testing.T) {
	if err := NotifyReply("dm", "x", "", "", "hello"); err == nil {
		t.Fatal("a stopped core took a reply")
	}
	startOne(t)
	f := &fakeActions{}
	before := actionsOf
	actionsOf = func(*instance) noticeActions { return f }
	t.Cleanup(func() { actionsOf = before })

	if err := NotifyReply("group", "g1", "c1", "t1", "hello"); err != nil {
		t.Fatal(err)
	}
	if f.ref != (v2api.ChatRef{Kind: "group", ID: "g1", Channel: "c1"}) || f.req.Text != "hello" || f.req.Thread != "t1" {
		t.Fatalf("sent %+v to %+v", f.req, f.ref)
	}
	f.req = v2api.SendRequest{}
	if err := NotifyReply("dm", "x", "", "", "  "); err == nil || f.req.Text != "" {
		t.Fatal("an empty reply was sent")
	}
	if err := NotifyMarkRead("dm", "x", "", "m9"); err != nil || f.read != "m9" || f.ref.ID != "x" {
		t.Fatalf("read %q of %+v: %v", f.read, f.ref, err)
	}
}

func TestTheNoticeOfAMessageNamesItsChatAndHoldsTextOnlyByChoice(t *testing.T) {
	m := convlog.Message{ID: "m1", Author: "peer", Text: `secret "words"`, Channel: "c1"}
	c := app.ConvChange{Ref: app.ChatRef{Kind: app.KindGroup, ID: "g1"}, Conversation: app.ConvEntry{Name: "Friends"}}
	r := newsRules{show: func() bool { return false }, who: func(string) string { return "Ann" }}
	off := noticeOfMessage(newMentionEvent, c, m, r)
	for _, secret := range []string{"secret", "Friends", "Ann"} {
		if strings.Contains(off, secret) {
			t.Fatalf("hidden by default, yet the event holds %q: %s", secret, off)
		}
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(off), &got); err != nil {
		t.Fatal(err)
	}
	if got["chat"] != "g1" || got["channel"] != "c1" || got["msg"] != "m1" || got["loud"] != true {
		t.Fatalf("event %s", off)
	}
	r.show = func() bool { return true }
	on := noticeOfMessage(newMessageEvent, c, m, r)
	got = nil
	if err := json.Unmarshal([]byte(on), &got); err != nil {
		t.Fatal(err)
	}
	if got["name"] != "Friends" || got["author"] != "Ann" || got["text"] != `secret "words"` {
		t.Fatalf("event %s", on)
	}
	if req := noticeOfMessage(newRequestEvent, c, m, r); req != newRequestEvent {
		t.Fatalf("a stranger's request got more: %s", req)
	}
}

func TestNamesAndTextInNotificationsAreOffUntilChosen(t *testing.T) {
	startOne(t)
	ask := func() string {
		t.Helper()
		out, err := Call("NoticeShowText", "[]")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := ask(); got != "false" {
		t.Fatalf("by default %s", got)
	}
	if _, err := Call("SetNoticeShowText", "[true]"); err != nil {
		t.Fatal(err)
	}
	if got := ask(); got != "true" {
		t.Fatalf("after choosing %s", got)
	}
}
