package app

import "time"

// The registry of the ephemeral events of a call (CALL-EVENTS-1, docs/protocol/v2/call-events.md).
// This file is a stub that lets the tests compile; the registry follows in the next commit.

// maxEventCounters bounds the rate counters a node keeps (call-events.md §3.2).
const maxEventCounters = 4096

type eventType struct {
	Kind         string
	Size         int
	Burst        int
	Window       time.Duration
	Switch       string
	NeverJournal bool
}

// callEventTypes is the registry: kind -> type. Empty until the registry is built.
var callEventTypes = map[string]*eventType{}

// eventLimiter counts events per key, at the receiver.
type eventLimiter struct{}

func newEventLimiter() *eventLimiter { return &eventLimiter{} }

func (l *eventLimiter) admit(key string, burst int, window time.Duration, now time.Time) bool {
	return true
}

func (l *eventLimiter) size() int { return 0 }

// RoomSwitches is what this node knows of the switches of a room (name -> on).
func (a *App) RoomSwitches(group, room string) map[string]bool { return nil }

// knownSwitch says whether name is a room switch of the registry.
func knownSwitch(name string) bool { return false }
