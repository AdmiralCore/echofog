package app

import (
	"testing"
	"time"
)

// the built-in registry, for the tests that look at it without an App
var builtinEvents = newEventRegistry()

// Two Apps share neither the registry of call events nor the count of invitations.
func TestTwoAppsShareNoState(t *testing.T) {
	one, two := &App{}, &App{}
	one.registry().register(eventType{
		Kind: "mine", Screen: "callmine", Size: 512, Burst: 1, Window: time.Second, Switch: "mine", NeverJournal: true,
		Decode: func(*callWire) (callPayload, bool) { return callPayload{}, true },
		Fill:   func(*GroupEvent, callPayload) {},
	})
	if two.registry().types["mine"] != nil || two.registry().knownSwitch("mine") {
		t.Fatal("a type registered in one App is known to another")
	}
	now := int64(1000)
	one.invites.countLocked("g", now)
	if n := two.invites.countLocked("g", now); n != 1 {
		t.Fatalf("the second App counts %d invitations of the group, want its own 1", n)
	}
}
