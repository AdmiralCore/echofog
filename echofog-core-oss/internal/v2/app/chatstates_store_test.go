package app_test

import (
	"fmt"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/chat"
)

func msgID(i int) [16]byte {
	var id [16]byte
	id[0], id[1], id[2] = byte(i), byte(i>>8), byte(i>>16)
	id[15] = 1
	return id
}

func eventName(i int) string { return fmt.Sprintf("ev-%06d", i) }

// Own messages that were delivered stay delivered after the app is restarted; the ones that were not are not guessed.
func TestDeliveredSurvivesARestart(t *testing.T) {
	kv := newKV()
	s := app.NewChatStatesKV(kv)
	app.NoteStateForTest(s, msgID(1), eventName(1))
	app.NoteStateForTest(s, msgID(2), eventName(2))
	app.NoteStateForTest(s, msgID(3), eventName(3))
	s.OnStatus(msgID(1), chat.StateDelivered)
	s.OnStatus(msgID(2), chat.StateMailbox)

	again := app.NewChatStatesKV(kv)
	if st, ok := again.StateOf(eventName(1)); !ok || st != app.StateDelivered {
		t.Fatalf("a delivered message after a restart: %q %v, want delivered", st, ok)
	}
	for _, i := range []int{2, 3} {
		if st, ok := again.StateOf(eventName(i)); ok && st == app.StateDelivered {
			t.Fatalf("message %d came back as delivered, but it never was", i)
		}
	}
}

// After a restart a message that is sent again, or a status of a message nobody knows, does not take "delivered" away.
func TestDeliveredStaysAfterARestartAndAResend(t *testing.T) {
	kv := newKV()
	s := app.NewChatStatesKV(kv)
	app.NoteStateForTest(s, msgID(1), eventName(1))
	s.OnStatus(msgID(1), chat.StateDelivered)

	again := app.NewChatStatesKV(kv)
	app.NoteStateForTest(again, msgID(9), eventName(1)) // the same event goes out once more
	again.OnStatus(msgID(9), chat.StateWaiting)
	again.OnStatus(msgID(77), chat.StateFailed) // a message of the earlier run: nothing to attach it to
	if st, _ := again.StateOf(eventName(1)); st != app.StateDelivered {
		t.Fatalf("state %q after a resend, want delivered", st)
	}
	third := app.NewChatStatesKV(kv)
	if st, _ := third.StateOf(eventName(1)); st != app.StateDelivered {
		t.Fatalf("state %q after a second restart, want delivered", st)
	}
}

// The saved marks are bounded like the ones in memory: the oldest go first, in the store too.
func TestPersistedDeliveryIsBounded(t *testing.T) {
	kv := newKV()
	s := app.NewChatStatesKV(kv)
	n := app.MaxTrackedStates + 50
	for i := 0; i < n; i++ {
		app.NoteStateForTest(s, msgID(i), eventName(i))
		s.OnStatus(msgID(i), chat.StateDelivered)
	}
	kv.mu.Lock()
	stored := len(kv.m)
	kv.mu.Unlock()
	if stored > app.MaxTrackedStates {
		t.Fatalf("%d records in the store, want at most %d", stored, app.MaxTrackedStates)
	}
	again := app.NewChatStatesKV(kv)
	if _, ok := again.StateOf(eventName(0)); ok {
		t.Error("the oldest mark is still there after the bound")
	}
	if st, ok := again.StateOf(eventName(n - 1)); !ok || st != app.StateDelivered {
		t.Errorf("the newest mark: %q %v", st, ok)
	}
}

// The saved mark is what dress() shows: own messages of an earlier run are delivered, not "not sent".
func TestChatStatesKVWithoutStoreStillWorks(t *testing.T) {
	s := app.NewChatStatesKV(nil)
	app.NoteStateForTest(s, msgID(1), eventName(1))
	s.OnStatus(msgID(1), chat.StateDelivered)
	if st, _ := s.StateOf(eventName(1)); st != app.StateDelivered {
		t.Fatalf("state %q", st)
	}
}
