package app

import "context"

// RefreshSpacesForTest runs one pass of the space worker.
func (a *App) RefreshSpacesForTest(ctx context.Context) bool { return a.refreshSpaces(ctx) }
