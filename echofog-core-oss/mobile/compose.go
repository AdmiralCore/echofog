package mobile

import (
	"context"
	"encoding/hex"
	"errors"
	"sync"

	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// rtRef is the runtime, set once node.New returns: the services are built before it exists and reach
// it through this reference.
type rtRef struct {
	mu sync.RWMutex
	rt *node.Runtime
}

func (r *rtRef) get() *node.Runtime   { r.mu.RLock(); defer r.mu.RUnlock(); return r.rt }
func (r *rtRef) set(rt *node.Runtime) { r.mu.Lock(); r.rt = rt; r.mu.Unlock() }

// lazyChat sends through the chat service of the runtime once it runs.
type lazyChat struct{ r *rtRef }

func (l lazyChat) Send(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) ([16]byte, error) {
	rt := l.r.get()
	if rt == nil || rt.Chat() == nil {
		return [16]byte{}, errors.New("chat is not running")
	}
	return rt.Chat().Send(ctx, to, m)
}

func accountPub(a []byte) ([32]byte, bool) {
	var pub [32]byte
	if len(a) != 1+len(pub) {
		return pub, false
	}
	copy(pub[:], a[1:])
	return pub, true
}

// directory finds the account key behind a node ID: the card book first, then the DHT.
type directory struct {
	r    *rtRef
	self [32]byte
	pub  [32]byte
}

func (d directory) Pub(ctx context.Context, nd [32]byte) ([32]byte, error) {
	if nd == d.self {
		return d.pub, nil
	}
	rt := d.r.get()
	if rt == nil {
		return [32]byte{}, errors.New("runtime is not running")
	}
	if dl := rt.Cards().Devices(node.NodeID(nd)); dl != nil {
		if pub, ok := accountPub(dl.Account); ok {
			return pub, nil
		}
	}
	if cl := rt.DHT(); cl != nil {
		res, err := cl.Resolve(ctx, nd)
		if err != nil {
			return [32]byte{}, err
		}
		if res.Devices != nil {
			if pub, ok := accountPub(res.Devices.Account); ok {
				return pub, nil
			}
		}
	}
	return [32]byte{}, errors.New("account key is unknown")
}

// mobileLinks hands the card of a redeemed link to the runtime, so the first session can start.
type mobileLinks struct {
	*links.Service
	r *rtRef
}

func (l mobileLinks) Redeem(ctx context.Context, link string) (node.Peer, error) {
	peer, err := l.Service.Redeem(ctx, link)
	if err != nil {
		return peer, err
	}
	if rt := l.r.get(); rt != nil {
		if pv, e := l.Service.Open(link); e == nil && pv.Card != nil && pv.Card.Env != nil {
			_ = rt.IngestPeerCard(pv.Card.Env.Raw)
		}
	}
	return peer, nil
}

// mailboxRelays lists the connected relays that keep queues (the mailbox role).
func mailboxRelays(rt *node.Runtime) [][32]byte {
	if rt == nil {
		return nil
	}
	var out [][32]byte
	for _, c := range rt.RelayCandidates() {
		if c.Connected && c.Flags&objects.FlagMailbox != 0 {
			out = append(out, [32]byte(c.Device))
		}
	}
	return out
}

// contactNodes lists the contacts' node IDs (the accounts told about a new queue).
func contactNodes(a *app.App) [][32]byte {
	if a == nil {
		return nil
	}
	cs, err := a.Contacts()
	if err != nil {
		return nil
	}
	var out [][32]byte
	for _, c := range cs {
		if b, err := hex.DecodeString(c.Node); err == nil && len(b) == 32 {
			out = append(out, [32]byte(b))
		}
	}
	return out
}
