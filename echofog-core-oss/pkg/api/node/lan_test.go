package node

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/v2/app"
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

// The whole-computer mode with its kill switch is the strict mode of auto-lan.md section 8: a hard off, and a
// full tunnel with "auto" is off too. The beacon must not go out around the tunnel.
func TestLANDiscoveryOffInTheWholeComputerMode(t *testing.T) {
	for _, mode := range []string{"auto", "on"} {
		api := newFacadeNode(t, config.ProtocolV2)
		f := &fakeWholeVPN{fakeVPN: &fakeVPN{}, supported: true}
		api.AttachV2(&egressApp{})
		api.AttachV2VPN(f)
		require.NoError(t, api.SetLANDiscovery(mode))
		require.False(t, api.lanSettings().Strict, "mode off: nothing locks")
		require.NoError(t, api.SetWholeComputer(true))
		api.nearby().Refresh()
		s := api.lanSettings()
		assert.True(t, s.Strict, "%s: strict while the whole-computer mode runs", mode)
		assert.True(t, s.FullTunnel, "%s: full tunnel", mode)
		st, err := api.GetLANDiscovery()
		require.NoError(t, err)
		assert.Equal(t, "locked", st.State)
		assert.Equal(t, "strict", st.Locked)
		assert.Equal(t, mode, st.Mode, "the choice is kept")
		// the mode off again: unlocked
		require.NoError(t, api.SetWholeComputer(false))
		api.nearby().Refresh()
		assert.False(t, api.lanSettings().Strict)
		_ = f
	}
}

// The saved anonymous mode wins over a later "on"; and a flip of the saved choice reaches the feature at
// once, not after the 2 s cache.
func TestLANDiscoveryOrderAndCache(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	api.AttachV2(&egressApp{})
	require.NoError(t, api.SetProxySettings("127.0.0.1:9050", ""))
	require.NoError(t, api.SetAnonymity(config.AnonTor, false))
	require.NoError(t, api.SetLANDiscovery("on"))
	assert.True(t, api.lanSettings().Anonymous, "anonymous first, then on: still locked")
	st, _ := api.GetLANDiscovery()
	assert.Equal(t, "locked", st.State)

	api2 := newFacadeNode(t, config.ProtocolV2)
	api2.AttachV2(&egressApp{})
	require.NoError(t, api2.SetLANDiscovery("on"))
	require.Equal(t, lan.ModeOn, api2.lanSettings().Mode)
	require.NoError(t, api2.SetLANDiscovery("off"))
	assert.Equal(t, lan.ModeOff, api2.lanSettings().Mode, "read again at once: the cache was dropped")
}

// With the VPN attached the network backend is wrapped; a running Tor must still lock the feature.
func TestLANDiscoveryTorRunningWithTheVPNAttached(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	api.AttachV2(&egressApp{st: app.NetStatus{Running: true, Proxy: "127.0.0.1:9050", Tor: true}})
	api.AttachV2VPN(&fakeVPN{})
	assert.True(t, api.lanSettings().Anonymous)
}

// "No way out" for the banner is the count of live sessions to devices that are not seen on this network:
// a session with a friend nearby is not the internet (auto-lan.md, AUTO-1-UI acceptance N2).
func TestLANDiscoveryOutsideSessions(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	api.AttachV2(&egressApp{st: app.NetStatus{Running: true, Sessions: 1, Peers: []app.PeerStatus{{Device: "aabbccdd", Path: "direct"}}}})
	api.nearby().Sink(lan.PublicEvent{Name: "lan.nearby", Device: "aabbccdd" + strings.Repeat("00", 28), On: true})
	st, err := api.GetLANDiscovery()
	require.NoError(t, err)
	assert.Equal(t, 0, st.Outside, "the only session is with a device nearby")

	api.AttachV2(&egressApp{st: app.NetStatus{Running: true, Sessions: 2, Peers: []app.PeerStatus{{Device: "aabbccdd"}, {Device: "11223344"}}}})
	st, _ = api.GetLANDiscovery()
	assert.Equal(t, 1, st.Outside, "a session with a device that is not nearby is a way out")
}

// Marking the network applies at once, is saved, and can be taken back; a network that cannot be told apart from
// others cannot be marked.
func TestLANNetworkMark(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	api.AttachV2(&egressApp{})
	require.Error(t, api.SetLANNetwork(true), "no identified network here")
	st, err := api.GetLANDiscovery()
	require.NoError(t, err)
	assert.Empty(t, st.Network)

	api.lan.here = func() []string { return []string{"cafe"} }
	st, _ = api.GetLANDiscovery()
	assert.Equal(t, "other", st.Network)
	assert.False(t, api.nearby().Own("cafe"), "nothing is marked by default")

	opts := api.nearby().Options()
	require.NotNil(t, opts.Own, "without it the auto mode opens nothing anywhere")

	require.NoError(t, api.SetLANNetwork(true))
	assert.True(t, api.nearby().Own("cafe"))
	assert.True(t, opts.Own("cafe"), "the feature is asked about the networks the user marked")
	st, _ = api.GetLANDiscovery()
	assert.Equal(t, "own", st.Network)
	assert.Equal(t, []string{"cafe"}, api.lanSaved().Networks)

	require.NoError(t, api.SetLANNetwork(false))
	assert.False(t, api.nearby().Own("cafe"))
	assert.Empty(t, api.lanSaved().Networks)
}

// A stop holds the lock of the stack while it waits for the goroutine of the feature: nothing that goroutine asks
// may take the lock.
func TestLANDiscoveryAsksNothingUnderTheStackLock(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	api.AttachV2(&egressApp{})
	api.v2l.Lock()
	defer api.v2l.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		opt := api.nearby().Options()
		opt.Settings()
		opt.Own("home")
		opt.Marked()
		opt.Contacts()
		opt.Sink(lan.PublicEvent{Name: "lan.nearby", Device: strings.Repeat("00", 32), On: true})
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("the feature waits for the lock of the stack")
	}
}
