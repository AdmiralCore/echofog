package app

import "context"

// RetryDueJoins is the background repeat of the waiting joins: the ones whose term has passed are left
// alone. (Stub: the red commit; the rule comes with the fix.)
func (a *App) RetryDueJoins(ctx context.Context) int {
	return a.retryWaiting(ctx, true)
}
