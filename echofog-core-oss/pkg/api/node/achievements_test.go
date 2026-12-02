package node

import (
	"testing"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/stretchr/testify/require"
)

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
