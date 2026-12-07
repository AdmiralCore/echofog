package node

import (
	"context"

	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/service"
)

// ObserveMailboxForTest calls saw with the authenticated peer of every mailbox/2 stream this relay
// serves, before serving it: what the operator of the relay can write down.
func ObserveMailboxForTest(r *Runtime, saw func(account, device [32]byte)) {
	key := [2]uint64{service.Mailbox, 2}
	r.mu.Lock()
	defer r.mu.Unlock()
	serve := r.handlers[key]
	r.handlers[key] = func(ctx context.Context, p Peer, st *mux.Stream) {
		saw([32]byte(p.Node), [32]byte(p.Device))
		serve(ctx, p, st)
	}
}
