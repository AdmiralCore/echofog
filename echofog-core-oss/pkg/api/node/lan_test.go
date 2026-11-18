package node

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/v2/lan"
)

// The switch of nearby contacts (auto-lan.md §8): auto by default, saved at once, and a hard off while the
// anonymous mode is saved: the beacon never goes out, whatever the saved mode says.
func TestLANDiscoverySettingAndHardOff(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	api.AttachV2(&egressApp{})

	st, err := api.GetLANDiscovery()
	require.NoError(t, err)
	assert.Equal(t, "auto", st.Mode)
	assert.Empty(t, st.Locked)
	assert.NotNil(t, st.Nearby, "the list is [] for the UI, not null")

	require.Error(t, api.SetLANDiscovery("sideways"))
	require.NoError(t, api.SetLANDiscovery("on"))
	st, _ = api.GetLANDiscovery()
	assert.Equal(t, "on", st.Mode)
	assert.Equal(t, lan.ModeOn, api.lanSettings().Mode, "mode on reaches the feature")

	// Tor saved: a hard off, and the mode "on" does not override it
	require.NoError(t, api.SetProxySettings("127.0.0.1:9050", ""))
	require.NoError(t, api.SetAnonymity(config.AnonTor, false))
	st, err = api.GetLANDiscovery()
	require.NoError(t, err)
	assert.Equal(t, "locked", st.State)
	assert.Equal(t, "anonymous", st.Locked)
	assert.Equal(t, "on", st.Mode, "the choice is kept for when the mode is left")
	assert.True(t, api.lanSettings().Anonymous, "the engine is told: hard off")

	// leaving the anonymous mode unlocks it
	require.NoError(t, api.SetAnonymity("", false))
	st, _ = api.GetLANDiscovery()
	assert.Empty(t, st.Locked)
}

// Protocol 1 has no such feature: the status says so and nothing is saved.
func TestLANDiscoveryProtocol1(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV1)
	st, err := api.GetLANDiscovery()
	require.NoError(t, err)
	assert.Equal(t, "unavailable", st.State)
	require.Error(t, api.SetLANDiscovery("on"))
}
