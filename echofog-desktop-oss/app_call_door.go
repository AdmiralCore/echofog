package main

import api "github.com/echofog/echofog-core/pkg/api/node"

// The door of a voice room (MSG-KNOCK-1b): a call that only who its starter or a moderator lets in may
// join. The knock reaches the openers as a "calldoor" group event; there is no "no" to a knocker.

// StartDoorRoomCall starts the call of a voice room with a door.
func (a *App) StartDoorRoomCall(groupID, room string) (api.GroupCall, error) {
	n := a.getAPI()
	if n == nil {
		return api.GroupCall{}, errNodeNotStarted
	}
	return n.StartDoorRoomCall(groupID, room)
}

// DoorWaiting lists the knocks waiting for an answer for a voice room's call.
func (a *App) DoorWaiting(groupID, room string) []api.DoorKnockDTO {
	n := a.getAPI()
	if n == nil {
		return nil
	}
	return n.DoorWaiting(groupID, room)
}

// DoorAdmit lets a knocker in; only the starter or a moderator may.
func (a *App) DoorAdmit(groupID, room, knocker string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.DoorAdmit(groupID, room, knocker)
}

// DoorDismiss takes a knock off the screen; the knocker is told nothing.
func (a *App) DoorDismiss(groupID, room, knocker string) {
	if n := a.getAPI(); n != nil {
		n.DoorDismiss(groupID, room, knocker)
	}
}

// DoorKnockCancel takes this device's own knock back.
func (a *App) DoorKnockCancel(callID string) {
	if n := a.getAPI(); n != nil {
		n.DoorKnockCancel(callID)
	}
}
