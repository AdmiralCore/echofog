package node

import (
	"encoding/json"
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"os"
)

// Achievements: personal and shared souvenirs counted on this device from the signed events of the
// conversation log (docs/protocol/v2/achievements.md). No server, no upload and no ranking; an item
// carries no conversation, peer, name or file.

type AchievementDTO = v2api.AchievementDTO

type AchievementsDTO = v2api.AchievementsDTO

// ChatAchievements counts the achievements of this profile. The personal ones are absent when the
// switch is on; the shared ones stay, because they describe a conversation, not a person.
func (n *NodeApi) ChatAchievements() (AchievementsDTO, error) {
	return n.Achievements(n.achievementsHidden())
}

// AchievementsHidden reports the local "do not show my achievements" switch.
func (n *NodeApi) AchievementsHidden() (bool, error) {
	if n.node == nil || n.node.Cfg == nil {
		return false, errNoChat
	}
	return n.achievementsHidden(), nil
}

// SetAchievementsHidden stores the local "do not show my achievements" switch. It changes only the
// settings file of this profile and takes effect at once.
func (n *NodeApi) SetAchievementsHidden(on bool) error {
	if n.node == nil || n.node.Cfg == nil {
		return errNoChat
	}
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return saveSettingsLocked(n.node.Cfg, func(p *persistedSettings) { p.HideAchievements = on })
}

// achievementsHidden reads the switch under settingsMu.
func (n *NodeApi) achievementsHidden() bool {
	if n.node == nil || n.node.Cfg == nil {
		return false
	}
	settingsMu.Lock()
	defer settingsMu.Unlock()
	raw, err := os.ReadFile(settingsPath(n.node.Cfg))
	if err != nil {
		return false
	}
	var p persistedSettings
	if json.Unmarshal(raw, &p) != nil {
		return false
	}
	return p.HideAchievements
}

// ChatAchievements is the protocol 1 implementation: there is no conversation log to count, so the
// list is empty and the switch is still reported.
func (b *v1ChatBackend) Achievements(hidden bool) (AchievementsDTO, error) {
	return AchievementsDTO{Hidden: hidden, Items: []AchievementDTO{}}, nil
}
