package node

import (
	"context"
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

// The DHT as a place to find the card of an anchor of a member (ANCHOR-CARD-FALLBACK-1). Stub.

// anchorDHTTimeout bounds one look-up; anchorDHTPause is the pause before the same anchor is asked for again.
const (
	anchorDHTTimeout = 20 * time.Second
	anchorDHTPause   = 2 * time.Minute
)

func (r *Runtime) wantAnchorDHT(node [32]byte, hs []byte) {}

func (r *Runtime) lookupAnchor(ctx context.Context, node [32]byte) ([]*objects.Card, error) {
	return nil, errors.New("stub")
}
