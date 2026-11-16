package app

import "time"

// NoDiceTimers makes the engine's timers never fire on their own: a test runs them with TickDice, after it has moved
// the clock.
func (a *App) NoDiceTimers() {
	a.gc.mu.Lock()
	defer a.gc.mu.Unlock()
	a.gc.diceAfter = func(time.Duration, func()) *time.Timer { return time.NewTimer(24 * time.Hour) }
}

// TickDice runs the timers of a room's engine now.
func (a *App) TickDice(group, room string) {
	key := callKey(group, room)
	a.gc.mu.Lock()
	dr := a.gc.dice[key]
	a.gc.mu.Unlock()
	if dr != nil {
		a.diceTick(key, dr)
	}
}

// SampleTrouble gives the node's look at itself by hand: a wall clock that jumped, a network, live sessions.
func (a *App) SampleTrouble(jumped bool, net string, live int) {
	a.dg.sample(a.nowT(), jumped, net, live)
}

// MemberFreshNow asks the node's own record whether a member is fresh in a group.
func (a *App) MemberFreshNow(group string, node [32]byte) bool { return a.memberFresh(group, node) }

// ImpairedSince asks the node's own record whether it was in trouble since t.
func (a *App) ImpairedSince(t time.Time) bool { return a.dg.impairedSince(t) }
