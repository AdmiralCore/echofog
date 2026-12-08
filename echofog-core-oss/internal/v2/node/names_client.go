package node

import (
	"context"
	"errors"
	"fmt"
	"time"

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

// NamesNet is the way a names client of this node reaches a server of the signed list.
func (r *Runtime) NamesNet() names.Net { return namesNet{r} }

type namesNet struct{ r *Runtime }

func (n namesNet) Open(ctx context.Context, server names.ServerLine) (names.Stream, func(), error) {
	card, err := n.r.nameServerCard(ctx, server)
	if err != nil {
		return nil, nil, err
	}
	return n.r.OpenNames(ctx, card)
}

// nameServerCard is a card of the server in force: one held, or one the DHT has under its node ID.
// It has to be of the device the signed list names, so that whoever else publishes under that node
// ID is not taken for the server (names.md §6).
func (r *Runtime) nameServerCard(ctx context.Context, server names.ServerLine) (*objects.Card, error) {
	pick := func(cards []*objects.Card) *objects.Card {
		for _, c := range cards {
			if c == nil || c.NodeID != server.Node || c.DeviceID != server.Device {
				continue
			}
			if fresh, err := objects.VerifyCard(c.Env.Raw, r.clock.Now()); err == nil {
				return fresh
			}
		}
		return nil
	}
	if card := pick(r.cardBook.LatestCards(0)); card != nil {
		return card, nil
	}
	found, err := r.lookupAnchor(ctx, server.Node)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", names.ErrServerUnknown, err)
	}
	if card := pick(found); card != nil {
		return card, nil
	}
	return nil, names.ErrServerUnknown
}

// NameInvites makes the contact link a findable name carries: an invitation of its own, apart from
// the standing link (names.md §3).
func (r *Runtime) NameInvites() names.Invites { return nameInvites{r} }

type nameInvites struct{ r *Runtime }

func (n nameInvites) Reach(ctx context.Context) (string, time.Time, error) {
	if !n.r.ReachOnly() {
		return "", time.Time{}, ErrNotReachOnly
	}
	in, err := n.r.accessMgr.NameInvite(ctx)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("node: invitation of the name: %w", err)
	}
	return n.r.heldLink(ctx, in)
}

// Revoke also works on a node that listens now: the link it made while hidden is to end.
func (n nameInvites) Revoke(ctx context.Context) error {
	if n.r.accessMgr == nil {
		return nil
	}
	err := n.r.accessMgr.RevokeNameInvites(ctx)
	n.r.relayc.kickRegister()
	if err != nil {
		return fmt.Errorf("node: revoke the invitations of the name: %w", err)
	}
	return nil
}
