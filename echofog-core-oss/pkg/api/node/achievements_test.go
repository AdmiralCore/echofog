package node

import (
	"encoding/json"
	"testing"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/v2/achieve"
	"github.com/stretchr/testify/require"
)

// fakeAchieveMsg stands in for the app layer: it embeds the interface so every call a test did not
// expect panics, and answers only the achievements list.
type fakeAchieveMsg struct {
	v2Messenger
	items []achieve.Item
}

func (f fakeAchieveMsg) ChatAchievements(bool) ([]achieve.Item, error) { return f.items, nil }

func TestAchievementsSwitchIsStoredAndRespected(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV1)
	on, err := api.AchievementsHidden()
	require.NoError(t, err)
	require.False(t, on)

	require.NoError(t, api.SetAchievementsHidden(true))
	on, err = api.AchievementsHidden()
	require.NoError(t, err)
	require.True(t, on)

	// saving the ordinary settings must not wipe the switch: it lives in the same file but is not
	// part of SettingsDTO
	s, err := api.GetSettings()
	require.NoError(t, err)
	require.NoError(t, api.SetSettings(s))
	on, err = api.AchievementsHidden()
	require.NoError(t, err)
	require.True(t, on)

	// protocol 1 has no conversation log to count, but the list and the switch still answer
	dto, err := api.ChatAchievements()
	require.NoError(t, err)
	require.True(t, dto.Hidden)
	require.Empty(t, dto.Items)
}

func TestAchievementsDTOHasNoConversationOrPeer(t *testing.T) {
	b := &v2MsgBackend{app: fakeAchieveMsg{items: []achieve.Item{
		{ID: achieve.IDMessages1000, Kind: achieve.KindPersonal, Progress: 1000, Goal: 1000, Unlocked: true},
		{ID: achieve.IDYearTogether, Kind: achieve.KindShared, Progress: 365, Goal: 365, Unlocked: true, At: 1770000000000},
	}}}
	dto, err := b.Achievements(false)
	require.NoError(t, err)
	require.Len(t, dto.Items, 2)
	require.Equal(t, achieve.IDMessages1000, dto.Items[0].ID)
	require.Equal(t, achieve.KindShared, dto.Items[1].Kind)

	blob, err := json.Marshal(dto)
	require.NoError(t, err)
	for _, private := range []string{"conv", "peer", "name", "file", "group", "title"} {
		require.NotContains(t, string(blob), `"`+private+`"`, "the DTO carries no %s", private)
	}
}

func TestAchievementsBackendWithoutTheAppSaysNotBuilt(t *testing.T) {
	b := &v2MsgBackend{app: nil}
	_, err := b.Achievements(false)
	require.ErrorIs(t, err, ErrV2NotBuilt)
}
