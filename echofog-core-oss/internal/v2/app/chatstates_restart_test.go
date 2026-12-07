package app_test

import (
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/chat"
)

// What the outbox knows of a letter is told after a restart too: a letter that was given up, whose
// address is stale or that lies in a mailbox is not shown as merely queued.
func TestStatesOfTheOutboxAreToldAfterARestart(t *testing.T) {
	kv := newKV()
	s := app.NewChatStatesKV(kv)
	held := map[[16]byte]struct {
		st   chat.State
		why  string
		want string
	}{
		msgID(1): {chat.StateFailed, "the recipient refused it", app.StateExpired},
		msgID(2): {chat.StateStale, "the mailbox of the recipient is unavailable", app.StateStale},
		msgID(3): {chat.StateMailbox, "", app.StateRelayed},
		msgID(4): {chat.StateWaiting, "", app.StateOffline},
	}
	for i := 1; i <= len(held); i++ {
		s.SentStateForTest(msgID(i), eventName(i))
	}

	again := app.NewChatStatesKV(kv)
	again.Saved = func(id [16]byte) (chat.State, string, bool) {
		h, ok := held[id]
		return h.st, h.why, ok
	}
	again.Why = func(id [16]byte) string { return held[id].why }
	told := map[string]string{} // event → the reason that came with its state
	again.WatchForTest(func(event, state, why string) { told[event] = why })
	for i := 1; i <= len(held); i++ {
		want := held[msgID(i)]
		if st, ok := again.StateOf(eventName(i)); !ok || st != want.want {
			t.Fatalf("message %d after a restart: %q %v, want %q", i, st, ok, want.want)
		}
	}
	for _, i := range []int{1, 2} {
		if told[eventName(i)] != held[msgID(i)].why {
			t.Fatalf("message %d: told the reason %q, want %q", i, told[eventName(i)], held[msgID(i)].why)
		}
	}
}

// The list of messages says why a letter waits, after a restart too; a letter that arrived has no reason.
func TestTheListSaysWhyALetterWaits(t *testing.T) {
	kv := newKV()
	s := app.NewChatStatesKV(kv)
	held := map[[16]byte]struct {
		st   chat.State
		why  string
		want string
	}{
		msgID(1): {chat.StateWaiting, "chat: no forwarding relay", "chat: no forwarding relay"},
		msgID(2): {chat.StateStale, "the mailbox of the recipient is unavailable", "the mailbox of the recipient is unavailable"},
		msgID(3): {chat.StateMailbox, "chat: relay unreachable", ""},
		msgID(4): {chat.StateDelivered, "chat: relay unreachable", ""},
	}
	var list []convlog.Message
	for i := 1; i <= len(held); i++ {
		s.SentStateForTest(msgID(i), eventName(i))
		list = append(list, convlog.Message{ID: eventName(i), Mine: true})
	}

	again := app.NewChatStatesKV(kv)
	again.Saved = func(id [16]byte) (chat.State, string, bool) {
		h, ok := held[id]
		return h.st, h.why, ok
	}
	for i, m := range app.DressForTest(again, list) {
		if want := held[msgID(i+1)].want; m.Reason != want {
			t.Fatalf("message %d (%s): reason %q, want %q", i+1, m.State, m.Reason, want)
		}
	}
}
