package app

import (
	"context"
	"time"

	"github.com/echofog/echofog-core/internal/v2/chat"
)

type storedKey struct{}

// WithStored says when the message of chat/2 taken with ctx came to lie where this node got it from:
// on a mailbox relay, or here for one of a session (chat.Incoming.Stored). Zero: not known.
func WithStored(ctx context.Context, at time.Time) context.Context {
	if at.IsZero() {
		return ctx
	}
	return context.WithValue(ctx, storedKey{}, at)
}

// storedAt is when the letter a message came in was stored: that of a member, or one of chat/2.
func storedAt(ctx context.Context) (time.Time, bool) {
	if at, ok := chat.LetterStored(ctx); ok {
		return at, true
	}
	at, ok := ctx.Value(storedKey{}).(time.Time)
	return at, ok
}
