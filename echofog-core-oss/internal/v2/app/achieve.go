package app

import (
	"github.com/echofog/echofog-core/internal/v2/achieve"
)

// ChatAchievements counts the personal and shared achievements of this account from its own
// conversation log (docs/protocol/v2/achievements.md). It never goes to the network, never reads
// the reading device's clock and never hands out a conversation, peer or file.
//
// hidePersonal is the "do not show my achievements" switch: when it is on, the personal items are
// not counted and are absent from the result, while the shared ones stay.
func (a *App) ChatAchievements(hidePersonal bool) ([]achieve.Item, error) {
	cv, err := a.convs()
	if err != nil {
		return nil, ErrChatOff
	}
	log := cv.Log()
	return achieve.FromLog(log, achieve.Options{Self: log.Self().String(), HidePersonal: hidePersonal}), nil
}
