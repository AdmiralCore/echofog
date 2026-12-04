package app

import (
	"slices"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/chat"
)

// A message whose address went stale is told as such, with the reason, and goes on from there; one
// given up is told with its reason too.
func TestAStaleAndAFailedMessageAreToldWithTheirReason(t *testing.T) {
	s := NewChatStates()
	s.Why = func([16]byte) string { return "the address of the recipient is stale" }
	a := &App{cfg: Config{States: s}}
	var got []string
	defer a.SubscribeStates(func(m MessageState) { got = append(got, m.ID+" "+m.State+" "+m.Reason) })()
	id := [16]byte{1}
	s.note(id, "ev1")
	s.OnStatus(id, chat.StateMailbox)
	s.OnStatus(id, chat.StateStale)
	s.OnStatus(id, chat.StateMailbox)
	s.Why = func([16]byte) string { return "the recipient refused it" }
	s.OnStatus(id, chat.StateFailed)
	want := []string{"ev1 relayed ", "ev1 stale the address of the recipient is stale", "ev1 relayed ", "ev1 expired the recipient refused it"}
	if !slices.Equal(got, want) {
		t.Fatalf("told %q, want %q", got, want)
	}
}
