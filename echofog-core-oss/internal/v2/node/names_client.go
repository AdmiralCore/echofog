package node

import (
	"context"
	"errors"
	"fmt"

	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/names"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/relay"
	"github.com/echofog/echofog-core/internal/v2/service"
)

// OpenNames opens a names/1 stream to the name server of card (names.md §6): a session of its own
// under an identity made for it, through a relay that is not that server and never directly,
// whatever the route setting. Nothing of this node's account is in it. close ends the session.
func (r *Runtime) OpenNames(ctx context.Context, card *objects.Card) (names.Stream, func(), error) {
	if card == nil {
		return nil, nil, fmt.Errorf("%w: no card of the name server", ErrPeerCard)
	}
	if !r.running() {
		return nil, nil, ErrClosed
	}
	r.services.UseSpec(names.Spec(), names.Version)
	tw, err := identity.NewThrowaway()
	if err != nil {
		return nil, nil, fmt.Errorf("node: throwaway identity: %w", err)
	}
	local, err := r.throwawayLocal(ctx, tw)
	if err != nil {
		tw.Destroy()
		return nil, nil, err
	}
	// the server's card is known from the signed list: the handshake is keyed by it, so the server
	// is authenticated and this node is not
	local.Suites = []uint16{handshake.SuiteXK}
	offers := local.Services[:0]
	for _, o := range local.Services {
		if uint64(o.ID) == service.Names {
			offers = append(offers, o)
		}
	}
	local.Services = offers
	peer, st, err := r.Open(ctx, DeviceID(card.DeviceID), service.Names,
		DialOpt{Card: card, Local: &local, ViaRelay: true, hidden: true})
	if err != nil {
		tw.Destroy()
		if errors.Is(err, relay.ErrNoRelay) {
			return nil, nil, fmt.Errorf("%w: %w", names.ErrNoRelay, err)
		}
		return nil, nil, err
	}
	return st, func() {
		if est := r.sessionBySID(peer.SID); est != nil && est.Session != nil {
			_ = est.Session.Close()
		}
		tw.Destroy()
	}, nil
}
