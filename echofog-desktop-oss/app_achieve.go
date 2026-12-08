package main

import (
	"encoding/base64"
	"errors"
	"os"

	api "github.com/echofog/echofog-core/pkg/api/node"
	"github.com/wailsapp/wails/v2/pkg/runtime"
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

// SaveAchievementCard asks where to save the achievement picture and writes the PNG there. The
// canvas is drawn in the window from the card's whitelist fields only; this side just stores the
// bytes. "" without error: the dialog was closed.
func (a *App) SaveAchievementCard(suggestedName, pngBase64 string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(pngBase64)
	if err != nil {
		return "", errors.New("bad picture")
	}
	if len(raw) < 8 || len(raw) > 8<<20 {
		return "", errors.New("bad picture size")
	}
	a.mu.RLock()
	ctx := a.ctx
	a.mu.RUnlock()
	path, err := runtime.SaveFileDialog(ctx, runtime.SaveDialogOptions{
		DefaultFilename: suggestedName,
		Filters:         []runtime.FileFilter{{DisplayName: "PNG (*.png)", Pattern: "*.png"}},
	})
	if err != nil || path == "" {
		return "", err
	}
	return path, os.WriteFile(path, raw, 0o600)
}
