package node

import (
	"context"
	"net/netip"

	"github.com/echofog/echofog-core/internal/v2/chat"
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

// MailOutForTest is the way this node's letters reach the queues of others.
func MailOutForTest(r *Runtime) *chat.MailboxMail { return r.mailOut }

// ForwarderForTest is a relay as the choice of a forwarder sees it.
type ForwarderForTest struct {
	Device   byte
	Operator string
	Network  netip.Prefix
}

// OrderForwardersForTest returns the first bytes of the relays in the order they would be asked.
func OrderForwardersForTest(m ForwarderForTest, list ...ForwarderForTest) (out []byte) {
	traits := func(f ForwarderForTest) forwarderTraits {
		return forwarderTraits{device: [32]byte{f.Device}, operator: f.Operator, network: f.Network}
	}
	var in []forwarderTraits
	for _, f := range list {
		in = append(in, traits(f))
	}
	for _, f := range orderForwarders(traits(m), in) {
		out = append(out, f.device[0])
	}
	return out
}

// EnsureForwardersForTest runs one round of keeping the mail relays connected.
func EnsureForwardersForTest(r *Runtime) { r.ensureForwarders() }
