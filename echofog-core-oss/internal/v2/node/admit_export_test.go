package node

import (
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// MarkAdmit marks queue as an admission queue this node writes into, as OfferAdmit does.
var MarkAdmit = func(r *Runtime, queue []byte, anchor [32]byte) error {
	return r.cfg.Store.Store(admitNS).Put([]byte(admitToKey+string(queue)), anchor[:])
}

// TargetsOf is where letters for a queue of an introduction go.
var TargetsOf = func(r *Runtime, q *chatpb.QueueRef, list []objects.Anchor) []chat.MailTarget {
	return r.targets(q, list)
}
