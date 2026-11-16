package app

import (
	"context"
	"time"
)

// RegisterTestEvent puts a type into the registry for one test: the kind, who may send it ("moderator",
// "host", "member"), and the screen event it makes. It returns the function that takes it out again.
func RegisterTestEvent(kind, who string) (unregister func()) {
	w := whoMember
	switch who {
	case "moderator":
		w = whoModerator
	case "host":
		w = whoHost
	}
	registerEvent(eventType{
		Kind: kind, Screen: "call" + kind, Size: 512, Burst: 50, Window: time.Second, Who: w, NeverJournal: true,
		Decode: func(*callWire) (callPayload, bool) { return callPayload{}, true },
		Fill:   func(*GroupEvent, callPayload) {},
	})
	return func() { delete(callEventTypes, kind) }
}

// SendTestEvent sends an event of a registered type from a node, as ThrowRoomReaction does for the throw.
func (a *App) SendTestEvent(ctx context.Context, kind, group, room, callID string) error {
	return a.sendCallEvent(ctx, callEventTypes[kind], group, room, callID, callWire{})
}
