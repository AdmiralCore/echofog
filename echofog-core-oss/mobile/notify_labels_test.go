package mobile

import (
	"encoding/json"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// 1082: a label the core wrote itself goes to the notification with its code, so that the phone says it in its language.
func TestTheNoticeNamesTheLabelsTheCoreWroteItself(t *testing.T) {
	m := convlog.Message{ID: "m1", Author: "peer", Text: "Альбом: 2",
		Metadata: `{"album":{"fids":["aa","bb"],"nocap":true}}`}
	c := app.ConvChange{Ref: app.ChatRef{Kind: app.KindGroup, ID: "g1"}, Conversation: app.ConvEntry{Name: "Контакт 1a2b3c"}}
	r := newsRules{show: func() bool { return true }, who: func(string) string { return "Контакт 4d5e6f" }}
	read := func() map[string]any {
		var got map[string]any
		if err := json.Unmarshal([]byte(noticeOfMessage(newMessageEvent, c, m, r)), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := read()
	if got["contact"] != "1a2b3c" || got["authorContact"] != "4d5e6f" || got["album"] != "2" {
		t.Fatalf("event %v", got)
	}
	m.Edited, m.Text = true, "the beach"
	c.Conversation.Name = "Friends"
	r.who = func(string) string { return "Ann" }
	got = read()
	for _, key := range []string{"contact", "authorContact", "album"} {
		if _, ok := got[key]; ok {
			t.Fatalf("%q for a text of a person: %v", key, got)
		}
	}
	r.show = func() bool { return false }
	m.Edited = false
	c.Conversation.Name = "Контакт 1a2b3c"
	got = read()
	for _, key := range []string{"contact", "album"} {
		if _, ok := got[key]; ok {
			t.Fatalf("hidden by default, yet %q is there: %v", key, got)
		}
	}
	if UnnamedContact("Контакт 1a2b3c") != "1a2b3c" || UnnamedContact("Контакт мамы") != "" || UnnamedContact("") != "" {
		t.Fatal("UnnamedContact")
	}
}
