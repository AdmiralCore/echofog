package app

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/chat"
)

// 1033: a message whose letter waits for the card of the anchor of its recipient says so.

func TestAMessageWhoseLetterWaitsSaysSoUntilItGoes(t *testing.T) {
	s := NewChatStates()
	var told []string
	s.Watch(func(_, state string) { told = append(told, state) })
	is := func(want string) {
		t.Helper()
		if got, _ := s.StateOf("e1"); got != want {
			t.Fatalf("state %q, want %q (told %v)", got, want, told)
		}
	}
	a, b := [32]byte{1}, [32]byte{2}
	s.Awaits(a, "e1")
	is(StateAwaiting)
	s.Awaits(b, "e1")
	s.Awaited(a, "e1", false)
	is(StateAwaiting) // the letter to the other still waits
	s.Awaited(b, "e1", false)
	is(StateOffline)
	s.Awaits(a, "e1")
	s.Awaited(a, "e1", true)
	is(StateRelayed) // a mailbox took it
	s.Awaits(b, "e1")
	is(StateRelayed) // what is further on does not go back
	if len(told) < 4 || told[0] != StateAwaiting {
		t.Fatalf("the window was told %v", told)
	}
}

func TestAWaitingMessageDoesNotFallBackToQueued(t *testing.T) {
	s := NewChatStates()
	var msg [16]byte
	msg[0] = 1
	s.note(msg, "e1")
	s.Awaits([32]byte{1}, "e1")
	s.OnStatus(msg, chat.StateWaiting)
	if got, _ := s.StateOf("e1"); got != StateAwaiting {
		t.Fatalf("state %q", got)
	}
	s.OnStatus(msg, chat.StateDelivered)
	s.Awaited([32]byte{1}, "e1", false)
	if got, _ := s.StateOf("e1"); got != StateDelivered {
		t.Fatalf("state %q", got)
	}
}
