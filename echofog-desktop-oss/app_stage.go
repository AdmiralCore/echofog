package main

import api "github.com/echofog/echofog-core/pkg/api/node"

// The stage of a voice room's call (MSG-STAGE-1, STAGE-UI-1): who speaks, the hands of the listeners, the host's give and take.

// StageInfo is the stage of the voice room's call this node knows; nil when there is no such call.
func (a *App) StageInfo(groupID, room string) (*api.StageDTO, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errNodeNotStarted
	}
	return n.StageInfo(groupID, room)
}

// StageSetMode starts or ends the stage (a host).
func (a *App) StageSetMode(groupID, room, callID string, on bool) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.StageSetMode(groupID, room, callID, on)
}

// StageGive gives the word to a member of the call (a host); peer is the member as the call's list names it.
func (a *App) StageGive(groupID, room, callID, peer string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.StageGive(groupID, room, callID, peer)
}

// StageTake takes the word back from a member of the call (a host).
func (a *App) StageTake(groupID, room, callID, peer string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.StageTake(groupID, room, callID, peer)
}

// StageHand raises or lowers this person's hand (a listener).
func (a *App) StageHand(groupID, room, callID string, up bool) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.StageHand(groupID, room, callID, up)
}
