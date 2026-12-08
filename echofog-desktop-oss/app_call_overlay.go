package main

import api "github.com/echofog/echofog-core/pkg/api/node"

// Scrawls over a stream and running comments (MSG-FUN-4, MSG-DANMAKU-1): call events of the room, not
// chat messages; the room's switches turn a kind of them off.

// SendRoomScrawl sends one segment of a scrawl (1..24 points in the video frame, a width class 1..3) over
// the stream of the voice room's call.
func (a *App) SendRoomScrawl(groupID, room, callID string, width int, points []api.ScrawlPointDTO) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.SendRoomScrawl(groupID, room, callID, width, points)
}

// SendRoomDanmaku sends a running comment (1..60 characters) over the stream of the voice room's call.
func (a *App) SendRoomDanmaku(groupID, room, callID, text, tone string) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.SendRoomDanmaku(groupID, room, callID, text, tone)
}

// SetRoomSwitch turns a kind of call events ("throw", "scrawl", "danmaku", "dice") on or off in the voice room;
// only the room's moderator may change it.
func (a *App) SetRoomSwitch(groupID, room, name string, allowed bool) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.SetRoomSwitch(groupID, room, name, allowed)
}

// RollDice opens a fair roll of a die (4, 6, 8, 10, 12, 20 sides) or a coin (2) among the people in the voice
// room's call (MSG-DICE-1). Everyone in the call gets the same result as a "calldice" group event.
func (a *App) RollDice(groupID, room, callID string, sides int) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.RollDice(groupID, room, callID, sides)
}

// SetDiceParticipation says whether this device takes part in the rolls of others; off, it only watches.
func (a *App) SetDiceParticipation(on bool) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.SetDiceParticipation(on)
}
