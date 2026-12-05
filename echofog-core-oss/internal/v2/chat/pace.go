package chat

import "context"

type urgentKey struct{}

// urgent marks a DELIVER that does not wait for the rate of a session.
func urgent(ctx context.Context) context.Context { return ctx }

// isUrgent reports whether the DELIVER of ctx does not wait.
func isUrgent(ctx context.Context) bool { return ctx.Value(urgentKey{}) != nil }
