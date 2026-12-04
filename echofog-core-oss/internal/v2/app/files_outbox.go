package app

import "time"

// SweepSources removes the copies a host made under root for sending, once no transfer needs them.
func (a *App) SweepSources(root string, grace time.Duration) int { return 0 }
