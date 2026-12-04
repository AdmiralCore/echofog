package mailbox

import (
	"context"
	"time"
)

// When a relay stored an item goes with its blob to the handler: it says how long ago the sender was
// in the network. It travels in the context, so that the handlers keep their signature.

type storedKey struct{}

// WithStored notes in ctx when the relay stored each of the blobs (unix seconds, as in ITEMS; 0:
// unknown). The blobs are known by their slices, not by their bytes.
func WithStored(ctx context.Context, blobs [][]byte, at []uint64) context.Context {
	m := make(map[*byte]uint64, len(blobs))
	for i, b := range blobs {
		if len(b) > 0 && i < len(at) && at[i] > 0 {
			m[&b[0]] = at[i]
		}
	}
	return context.WithValue(ctx, storedKey{}, m)
}

// StoredAt is when the relay stored a blob handed over with ctx.
func StoredAt(ctx context.Context, blob []byte) (time.Time, bool) {
	m, _ := ctx.Value(storedKey{}).(map[*byte]uint64)
	if len(blob) == 0 {
		return time.Time{}, false
	}
	at, ok := m[&blob[0]]
	if !ok {
		return time.Time{}, false
	}
	return time.Unix(int64(at), 0), true
}
