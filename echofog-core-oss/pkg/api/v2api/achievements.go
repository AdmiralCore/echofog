package v2api

import "github.com/echofog/echofog-core/internal/v2/achieve"

// ChatAchievements is the protocol 2 implementation. The app layer computes the list; a backend
// that cannot (an older test stand-in) says so rather than inventing zeros.
func (b *MsgBackend) Achievements(hidden bool) (AchievementsDTO, error) {
	src, ok := b.app.(AchievementSource)
	if !ok {
		return AchievementsDTO{}, ErrNotBuilt
	}
	items, err := src.ChatAchievements(hidden)
	if err != nil {
		return AchievementsDTO{}, Err(err)
	}
	out := AchievementsDTO{Hidden: hidden, Items: make([]AchievementDTO, 0, len(items))}
	for _, it := range items {
		out.Items = append(out.Items, AchievementDTO{ID: it.ID, Kind: it.Kind, Progress: it.Progress,
			Goal: it.Goal, Unlocked: it.Unlocked, At: it.At})
	}
	return out, nil
}

// AchievementSource is the part of *app.App the achievements list needs. It is separate from
// Messenger so the domain file that defines that interface does not have to grow.
type AchievementSource interface {
	ChatAchievements(hidePersonal bool) ([]achieve.Item, error)
}
