package node

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/config"
)

// A profile that chose no protocol runs protocol 2; protocol 1 is taken only when it is asked for:
// saved in the settings, ECHOFOG_PROTOCOL=1 or the launch flag.
func TestAProfileWithoutAChoiceRunsProtocol2(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("ECHOFOG_PROTOCOL", "")

	save := func(profile, settings string) {
		dir := filepath.Join(home, ".echofog", "profiles", profile)
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, settingsFileName), []byte(settings), 0o600))
	}

	require.Equal(t, config.ProtocolV2, GetConfiguredConfig("new").Protocol, "a new profile")
	save("other-settings", `{"socketBufferMB":8}`)
	require.Equal(t, config.ProtocolV2, GetConfiguredConfig("other-settings").Protocol, "settings without a choice")
	save("unknown", `{"protocol":9}`)
	require.Equal(t, config.ProtocolV2, GetConfiguredConfig("unknown").Protocol, "an unknown value is no choice")
	save("chose-1", `{"protocol":1}`)
	require.Equal(t, config.ProtocolV1, GetConfiguredConfig("chose-1").Protocol, "an explicit choice of 1 is kept")

	t.Setenv("ECHOFOG_PROTOCOL", "1")
	require.Equal(t, config.ProtocolV1, GetConfiguredConfig("new").Protocol, "the environment asks for 1")
	t.Setenv("ECHOFOG_PROTOCOL", "")
	ForceProtocol(config.ProtocolV1)
	t.Cleanup(func() { ForceProtocol(0) })
	require.Equal(t, config.ProtocolV1, GetConfiguredConfig("new").Protocol, "the launch flag asks for 1")
}

// The library defaults are as before: the v1 server and its tools build on them.
func TestTheLibraryDefaultStaysAsItWas(t *testing.T) {
	t.Setenv("ECHOFOG_PROTOCOL", "")
	require.Equal(t, config.ProtocolV1, config.DefaultConfig("t").Protocol)
}

// With nothing saved the next start takes the default, also when this run was forced to 1.
func TestSavedProtocolWithoutAChoiceIsTheDefault(t *testing.T) {
	t.Setenv("ECHOFOG_PROTOCOL", "")
	api := newFacadeNode(t, config.ProtocolV1)
	require.Equal(t, config.ProtocolV2, api.SavedProtocol())
	require.NoError(t, api.SetProtocol(config.ProtocolV1))
	require.Equal(t, config.ProtocolV1, api.SavedProtocol(), "a saved choice is told as it is")
}
