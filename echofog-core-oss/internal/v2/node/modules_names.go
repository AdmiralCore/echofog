package node

import (
	"context"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/names"
)

// NamesNamespace is the store namespace of the name server.
const NamesNamespace = "v2/names"

// NamesRole makes the node a name server (names.md).
type NamesRole struct {
	// Key is the names key, which the signed list names.
	Key *keys.Signer
	// EntryLine reports a line of the signed list of entry nodes.
	EntryLine func(line string) bool
	// Reserved is what the operator adds to the reserved names.
	Reserved []string
}

// NameServer is the directory of a name server, for its operator; nil on every other node.
func (r *Runtime) NameServer() *names.Server { return r.nameServer }

// registerNames registers names/1 on a name server. Other nodes do not offer it.
func (r *Runtime) registerNames() {
	role := r.cfg.Names
	if role == nil {
		return
	}
	srv, err := names.New(names.Config{
		KV: r.cfg.Store.Store(NamesNamespace), Key: role.Key, Device: [32]byte(r.identity.DeviceID),
		Now: r.clock.Now, IsRelay: r.listedAnchor, EntryLine: role.EntryLine, Reserved: role.Reserved, Log: r.log,
	})
	if err != nil {
		r.log.Warn("node: name server", "err", err)
		return
	}
	r.nameServer = srv
	r.Register(names.Spec(), func(ctx context.Context, p Peer, st *mux.Stream) {
		srv.Handle(ctx, p.SID, st)
	})
}
