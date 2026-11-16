package main

import api "github.com/echofog/echofog-core/pkg/api/node"

// The recap of a group (echofog-core-oss/docs/protocol/v2/wrapped.md): counted on this device from the signed
// events of the chat log; nobody is named and nothing is sent anywhere. The picture is saved by the same
// SaveAchievementCard as the achievements (the window draws it; this side only stores the bytes).

// ChatWrapped is the recap of a group for a month ("2026-03") or a year ("2026").
func (a *App) ChatWrapped(groupID, period string) (api.WrappedDTO, error) {
	n := a.getAPI()
	if n == nil {
		return api.WrappedDTO{}, errNodeNotStarted
	}
	return n.ChatWrapped(groupID, period)
}

// WrappedHidden reports the local "do not show me in recaps" switch.
func (a *App) WrappedHidden() (bool, error) {
	n := a.getAPI()
	if n == nil {
		return false, errNodeNotStarted
	}
	return n.WrappedHidden()
}

// SetWrappedHidden stores the local switch.
func (a *App) SetWrappedHidden(on bool) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.SetWrappedHidden(on)
}
