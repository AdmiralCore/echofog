package app

import (
	"slices"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/chat"
)

// A screen is told when a message of ours moves on, without reading the chat again (E19-2f).
func TestChatStatesTellsAChangeOnce(t *testing.T) {
	s := NewChatStates()
	var got []string
	cancel := s.Watch(func(event, state string) {
		if st, ok := s.StateOf(event); !ok || st != state { // called outside the lock
			t.Errorf("StateOf(%s) = %q, told %q", event, st, state)
		}
		got = append(got, event+" "+state)
	})
	id := [16]byte{1}
	s.note(id, "ev1")
	s.OnStatus(id, chat.StateMailbox)
	s.OnStatus(id, chat.StateMailbox) // nothing moved
	s.OnStatus(id, chat.StateDelivered)
	s.OnStatus(id, chat.StateWaiting)            // delivered is final
	s.OnStatus([16]byte{2}, chat.StateDelivered) // not a message of ours
	cancel()
	other := [16]byte{3}
	s.note(other, "ev2")
	s.OnStatus(other, chat.StateDelivered)
	if want := []string{"ev1 " + StateRelayed, "ev1 " + StateDelivered}; !slices.Equal(got, want) {
		t.Fatalf("told %v, want %v", got, want)
	}
}
