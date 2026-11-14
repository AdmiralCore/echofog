package main

// Throws at the speaker in a voice room (MSG-FUN-7): a call event of the room, not a chat message.

// ThrowRoomReaction throws a projectile ("tomato", "heart", "confetti" or "slipper") at the avatar
// of a peer in the voice room's call. Everybody in the call sees it.
func (a *App) ThrowRoomReaction(groupID, room, callID, target, kind string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.ThrowRoomReaction(groupID, room, callID, target, kind)
}

// SetRoomThrows turns throws in a voice room on or off; only the room's moderator may change it.
func (a *App) SetRoomThrows(groupID, room string, allowed bool) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.SetRoomThrows(groupID, room, allowed)
}
