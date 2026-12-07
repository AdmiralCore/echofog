package node

import (
	"encoding/hex"
	"testing"

	"github.com/echofog/echofog-core/internal/config"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The screens a new profile goes through, before its node has started.
var v2FirstRunFiles = []string{"lib/views/Auth.svelte", "lib/stores/session.js", "lib/components/LinkNewDevice.svelte"}

// No step of the first run runs into "not built": a method of the not-built backends that these screens call is
// either made only after the start, or it is called here on a node that has not started.
func TestV2FirstRunStepsNeverAnswerNotBuilt(t *testing.T) {
	probes := map[string]func(api *NodeApi) error{
		"SetAccessMode": func(api *NodeApi) error { return api.SetAccessMode("public") },
	}
	afterStart := map[string]bool{"GetMyID": true, "GetMyPubKey": true}
	pending := v2PendingMethods(t)
	calls := desktopAppCalls(t)
	probed := map[string]bool{}
	for method, files := range calls {
		for _, f := range v2FirstRunFiles {
			if len(files[f]) == 0 || !pending[method] || afterStart[method] {
				continue
			}
			probe := probes[method]
			if probe == nil {
				t.Errorf("%s calls %s, which is not built before the start: add a probe or move the call", f, method)
				continue
			}
			probed[method] = true
			require.NoError(t, probe(newFacadeNode(t, config.ProtocolV2)), method)
		}
	}
	require.True(t, probed["SetAccessMode"], "the access step is gone: the guard would pass for the wrong reason")
}

// The choice of the welcome screen is the mode of the very first start.
func TestV2AccessModeChosenBeforeTheStartApplies(t *testing.T) {
	p := newV2Peer(t, "first")
	require.NoError(t, p.api.SetAccessMode("hidden"))
	p.start()
	st, err := p.api.GetAccessStatus()
	require.NoError(t, err)
	assert.Equal(t, "hidden", st.Mode)

	// taken once: a later choice in the settings restarts the runtime and is not overwritten by it
	require.NoError(t, p.api.SetAccessMode("public"))
	st, err = p.api.GetAccessStatus()
	require.NoError(t, err)
	assert.Equal(t, "public", st.Mode)
	assert.Empty(t, savedSettings(p.node.Cfg).V2AccessChoice)
}

// A choice the node cannot run in is refused on the welcome screen, not at the start.
func TestV2AccessModeBeforeTheStartIsChecked(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	require.ErrorIs(t, api.SetAccessMode("hidden"), ErrAccessNoListen)
	require.Error(t, api.SetAccessMode("isolated"))
	assert.Empty(t, savedSettings(api.node.Cfg).V2AccessChoice)
}

// "Connected over the local network" is of the path in use, not of a contact that is only seen.
func TestLANSessionDevicesAreThoseOfALANPath(t *testing.T) {
	a, b, c := v2node.DeviceID{1}, v2node.DeviceID{2}, v2node.DeviceID{3}
	got := lanSessionDevices([]v2node.SessionStatus{{Device: a, Via: v2node.ViaLAN}, {Device: b, Via: v2node.ViaDirect}, {Device: c, Via: v2node.ViaRelay}})
	assert.Equal(t, map[string]bool{hex.EncodeToString(a[:]): true}, got)
}
