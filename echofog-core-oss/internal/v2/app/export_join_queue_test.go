package app

import "context"

// ServeJoinQueue and RetryEarlyJoins are what the background of a running app does every few seconds.
func (a *App) ServeJoinQueue(ctx context.Context)  { a.serveJoinQueue(ctx) }
func (a *App) RetryEarlyJoins(ctx context.Context) { a.retryEarlyJoins(ctx) }
