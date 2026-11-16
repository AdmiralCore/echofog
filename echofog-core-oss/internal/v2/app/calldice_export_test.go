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
