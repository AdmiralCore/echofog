package mobile

import (
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// PHONE-NOTIFY-2: a message that names the user (or answers in a followed thread) is told apart by the
// event, and the event still holds nothing of the message: no text, no author, no chat.
func TestANamedMessageHasItsOwnEvent(t *testing.T) {
	if newMentionEvent != `{"kind":"message.new","source":"chat","loud":true}` {
		t.Fatalf("the event is %s", newMentionEvent)
	}
	for _, key := range []string{"text", "author", "chat", "ref", "name"} {
		if strings.Contains(newMentionEvent, `"`+key+`":`) {
			t.Fatalf("the event holds %q", key)
		}
	}
	alert := func(m convlog.Message) string {
		switch m.Text {
		case "named":
			return app.AlertLoud
		case "silenced":
			return app.AlertNone
		}
		return app.AlertQuiet
	}
	for what, tc := range map[string]struct{ text, want string }{
		"a plain message": {"hi", newMessageEvent},
		"one that names":  {"named", newMentionEvent},
		"a silenced chat": {"silenced", ""},
	} {
		got := signalOf(change([]string{"1"}, convlog.Message{ID: "1", Text: tc.text, Kind: "text"}), rules(alert))
		if got != tc.want {
			t.Errorf("%s: signal %q, want %q", what, got, tc.want)
		}
	}
}

// A later message of the same change that names the user is not hidden by an earlier plain one.
func TestALaterMentionInTheSameChangeIsHeard(t *testing.T) {
	alert := func(m convlog.Message) string {
		if m.Text == "named" {
			return app.AlertLoud
		}
		return app.AlertQuiet
	}
	c := change([]string{"1", "2"},
		convlog.Message{ID: "1", Text: "hi", Kind: "text"}, convlog.Message{ID: "2", Text: "named", Kind: "text"})
	if got := signalOf(c, rules(alert)); got != newMentionEvent {
		t.Fatalf("signal %q, want the mention", got)
	}
}
