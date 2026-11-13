package node

import (
	"encoding/json"
	"os"

	"github.com/echofog/echofog-core/internal/v2/achieve"
)

// Achievements: personal and shared souvenirs counted on this device from the signed events of the
// conversation log (docs/protocol/v2/achievements.md). No server, no upload and no ranking; an item
// carries no conversation, peer, name or file.

// AchievementDTO is one achievement of the list.
type AchievementDTO struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // "personal" or "shared"
	Progress int    `json:"progress"`
	Goal     int    `json:"goal"`
	Unlocked bool   `json:"unlocked"`
	// At is the signed time (ms) at which the rule became true; 0 for a count goal.
	At int64 `json:"at,omitempty"`
}

// AchievementsDTO is the list and the state of the "do not show my achievements" switch.
type AchievementsDTO struct {
	Hidden bool             `json:"hidden"`
	Items  []AchievementDTO `json:"items"`
}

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

// ChatAchievements is the protocol 2 implementation. The app layer computes the list; a backend
// that cannot (an older test stand-in) says so rather than inventing zeros.
func (b *v2MsgBackend) Achievements(hidden bool) (AchievementsDTO, error) {
	src, ok := b.app.(achievementSource)
	if !ok {
		return AchievementsDTO{}, ErrV2NotBuilt
	}
	items, err := src.ChatAchievements(hidden)
	if err != nil {
		return AchievementsDTO{}, v2Err(err)
	}
	out := AchievementsDTO{Hidden: hidden, Items: make([]AchievementDTO, 0, len(items))}
	for _, it := range items {
		out.Items = append(out.Items, AchievementDTO{ID: it.ID, Kind: it.Kind, Progress: it.Progress,
			Goal: it.Goal, Unlocked: it.Unlocked, At: it.At})
	}
	return out, nil
}

// achievementSource is the part of *app.App the achievements list needs. It is separate from
// v2Messenger so the domain file that defines that interface does not have to grow.
type achievementSource interface {
	ChatAchievements(hidePersonal bool) ([]achieve.Item, error)
}
