package main

import (
	api "github.com/echofog/echofog-core/pkg/api/node"
)

// Achievements: personal and shared souvenirs counted on this device from the signed events of the
// chat log (echofog-core-oss/docs/protocol/v2/achievements.md). Nothing is sent anywhere.

// ChatAchievements is the list the achievements screen shows. With the "do not show my
// achievements" switch on, the personal items are absent and the shared ones stay.
func (a *App) ChatAchievements() (api.AchievementsDTO, error) {
	n := a.getAPI()
	if n == nil {
		return api.AchievementsDTO{}, errNodeNotStarted
	}
	return n.ChatAchievements()
}

// AchievementsHidden reports the local "do not show my achievements" switch.
func (a *App) AchievementsHidden() (bool, error) {
	n := a.getAPI()
	if n == nil {
		return false, errNodeNotStarted
	}
	return n.AchievementsHidden()
}

// SetAchievementsHidden stores the local switch; it takes effect at once and survives a restart.
func (a *App) SetAchievementsHidden(on bool) error {
	n := a.getAPI()
	if n == nil {
		return errNodeNotStarted
	}
	return n.SetAchievementsHidden(on)
}
