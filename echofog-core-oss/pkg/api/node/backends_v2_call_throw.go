package node

import (
	"context"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// v2GroupThrows is the part of *app.App the throws at the speaker use (MSG-FUN-7). It is kept apart
// from v2GroupCalls so that a call backend without it still answers the rest of the call API.
type v2GroupThrows interface {
	ThrowRoomReaction(ctx context.Context, group, room, callID, target, kind string) error
	SetRoomThrows(ctx context.Context, group, room string, allowed bool) error
}

var _ v2GroupThrows = (*app.App)(nil)

func (b *v2CallBackend) throwLayer() (v2GroupThrows, error) {
	g, err := b.groupCalls()
	if err != nil {
		return nil, err
	}
	t, ok := g.(v2GroupThrows)
	if !ok {
		return nil, errCallLayerOff
	}
	return t, nil
}

// ThrowRoomReaction throws a projectile at the avatar of a peer in a voice room's call (MSG-FUN-7).
// Everybody in the call sees it; it is a call event, not a chat message.
func (b *v2CallBackend) ThrowRoomReaction(groupID, room, callID, target, kind string) error {
	t, err := b.throwLayer()
	if err != nil {
		return err
	}
	ctx, cancel := v2Ctx()
	defer cancel()
	return v2Err(t.ThrowRoomReaction(ctx, groupID, room, callID, target, kind))
}

// SetRoomThrows turns throws in a voice room on or off: a room setting that only its moderator may
// change.
func (b *v2CallBackend) SetRoomThrows(groupID, room string, allowed bool) error {
	t, err := b.throwLayer()
	if err != nil {
		return err
	}
	ctx, cancel := v2Ctx()
	defer cancel()
	return v2Err(t.SetRoomThrows(ctx, groupID, room, allowed))
}

func (n *NodeApi) v2CallThrow() (*v2CallBackend, error) {
	if b, ok := n.backends.call.(*v2CallBackend); ok {
		return b, nil
	}
	return nil, errCallLayerOff
}

// ThrowRoomReaction throws a projectile at the speaker in a voice room's call.
func (n *NodeApi) ThrowRoomReaction(groupID, room, callID, target, kind string) error {
	b, err := n.v2CallThrow()
	if err != nil {
		return err
	}
	return b.ThrowRoomReaction(groupID, room, callID, target, kind)
}

// SetRoomThrows turns the room's throws on or off (a room moderator's setting).
func (n *NodeApi) SetRoomThrows(groupID, room string, allowed bool) error {
	b, err := n.v2CallThrow()
	if err != nil {
		return err
	}
	return b.SetRoomThrows(groupID, room, allowed)
}
