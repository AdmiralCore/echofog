package node

import (
	"context"

	"github.com/echofog/echofog-core/pkg/api/types"

	"github.com/echofog/echofog-core/internal/services/call/door"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// v2GroupDoor is the part of *app.App the door of a voice room uses (MSG-KNOCK-1b). It is kept apart from
// v2GroupCalls so that a call backend without it still answers the rest of the call API.
type v2GroupDoor interface {
	StartDoorRoomCall(ctx context.Context, group, room string) (app.GroupCallInfo, error)
	DoorKnock(ctx context.Context, callID string) error
	DoorKnockCancel(ctx context.Context, callID string)
	DoorWaiting(group, room string) []app.DoorKnockInfo
	DoorAdmit(ctx context.Context, group, room, knocker string) error
	DoorDismiss(group, room, knocker string)
	DoorAnnounceCoordinator(ctx context.Context, callID, coordinator string)
}

var _ v2GroupDoor = (*app.App)(nil)

// DoorKnockDTO is a knock waiting at the opener's node.
type DoorKnockDTO struct {
	From string `json:"from"` // hex node ID of the knocker
	At   int64  `json:"at"`
}

func (b *v2CallBackend) doorLayer() (v2GroupDoor, error) {
	g, err := b.groupCalls()
	if err != nil {
		return nil, err
	}
	d, ok := g.(v2GroupDoor)
	if !ok {
		return nil, errCallLayerOff
	}
	return d, nil
}

func (n *NodeApi) v2CallDoor() (*v2CallBackend, v2GroupDoor, error) {
	b, ok := n.backends.call.(*v2CallBackend)
	if !ok {
		return nil, nil, errCallLayerOff
	}
	d, err := b.doorLayer()
	return b, d, err
}

// StartDoorRoomCall starts the call of a voice room with a door: only who the starter or a moderator lets
// in is seated. Without a door, StartRoomCall is the call that anyone may join.
func (n *NodeApi) StartDoorRoomCall(groupID, room string) (GroupCall, error) {
	_, d, err := n.v2CallDoor()
	if err != nil {
		return GroupCall{}, err
	}
	ctx, cancel := v2Ctx()
	defer cancel()
	i, err := d.StartDoorRoomCall(ctx, groupID, room)
	if err != nil {
		return GroupCall{}, v2Err(err)
	}
	return groupCall(i), nil
}

// DoorWaiting lists the knocks waiting for an answer at this node for a voice room's call.
func (n *NodeApi) DoorWaiting(groupID, room string) []DoorKnockDTO {
	_, d, err := n.v2CallDoor()
	if err != nil {
		return nil
	}
	var out []DoorKnockDTO
	for _, k := range d.DoorWaiting(groupID, room) {
		out = append(out, DoorKnockDTO{From: k.From, At: k.At})
	}
	return out
}

// DoorAdmit lets a knocker in: it signs the ticket for the knocker's challenge and sends it to the knocker.
// Only the starter of the call or a moderator may.
func (n *NodeApi) DoorAdmit(groupID, room, knocker string) error {
	_, d, err := n.v2CallDoor()
	if err != nil {
		return err
	}
	ctx, cancel := v2Ctx()
	defer cancel()
	return v2Err(d.DoorAdmit(ctx, groupID, room, knocker))
}

// DoorDismiss takes a knock off the opener's screen. The knocker is told nothing.
func (n *NodeApi) DoorDismiss(groupID, room, knocker string) {
	if _, d, err := n.v2CallDoor(); err == nil {
		d.DoorDismiss(groupID, room, knocker)
	}
}

// DoorKnockCancel takes this node's own knock back.
func (n *NodeApi) DoorKnockCancel(callID string) {
	if _, d, err := n.v2CallDoor(); err == nil {
		ctx, cancel := v2Ctx()
		defer cancel()
		d.DoorKnockCancel(ctx, callID)
	}
}

// announceDoorCoordinator tells the group at once that this node now coordinates a call with a door, so a
// knocker that was never seated finds it without waiting for the next keep-alive (services.md 9.4.6).
func (b *v2CallBackend) announceDoorCoordinator(coordinator types.PeerID) {
	if coordinator != b.calls.Self() {
		return
	}
	snap, ok := b.cm().Snapshot()
	if !ok || !door.ValidID(snap.CallID) {
		return
	}
	d, err := b.doorLayer()
	if err != nil {
		return
	}
	ctx, cancel := v2Ctx()
	defer cancel()
	d.DoorAnnounceCoordinator(ctx, snap.CallID, coordinator.String())
}

// knockAfterJoin starts the knock when the call joined has a door and this node is not its coordinator: the
// call layer holds the join until an opener's ticket comes.
func (b *v2CallBackend) knockAfterJoin(callID, coordPeerID string) {
	if !door.ValidID(callID) || coordPeerID == "" {
		return
	}
	d, err := b.doorLayer()
	if err != nil {
		return
	}
	ctx, cancel := v2Ctx()
	defer cancel()
	_ = d.DoorKnock(ctx, callID)
}
