package mailbox

import (
	"context"
	"time"
)

// WithStored notes in ctx when the relay stored each of the blobs (unix seconds, as in ITEMS).
func WithStored(ctx context.Context, blobs [][]byte, at []uint64) context.Context { return ctx }

// StoredAt is when the relay stored a blob handed over with ctx.
func StoredAt(ctx context.Context, blob []byte) (time.Time, bool) { return time.Time{}, false }
