package app

import (
	"context"
	"time"
)

// WithStored says when the message taken with ctx came to lie where this node got it from.
func WithStored(ctx context.Context, at time.Time) context.Context { return ctx }
