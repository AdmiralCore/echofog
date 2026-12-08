package app

import (
	"context"
	"time"
)

// RegisterTestEvent puts a type into the registry of one App: the kind, who may send it ("moderator",
// "host", "member"), and the screen event it makes.
func (a *App) RegisterTestEvent(kind, who string) {
	w := whoMember
	switch who {
	case "moderator":
		w = whoModerator
	case "host":
		w = whoHost
	}
	a.registry().register(eventType{
		Kind: kind, Screen: "call" + kind, Size: 512, Burst: 50, Window: time.Second, Who: w, NeverJournal: true,
		Decode: func(*callWire) (callPayload, bool) { return callPayload{}, true },
		Fill:   func(*GroupEvent, callPayload) {},
	})
}

// SendTestEvent sends an event of a registered type from a node, as ThrowRoomReaction does for the throw.
func (a *App) SendTestEvent(ctx context.Context, kind, group, room, callID string) error {
	return a.sendCallEvent(ctx, a.registry().types[kind], group, room, callID, callWire{})
}
