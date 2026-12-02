package node

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/pkg/dto"
)

// Protocol 2 does not take a profile's own route yet. Each setting below asks for one: with any of
// them protocol 2 must not start its network, and a profile that chose no protocol stays on 1.
var ownRouteSettings = []struct{ name, settings string }{
	{"proxy", `"proxySet":true,"proxy":"127.0.0.1:1080"`},
	{"tor", `"proxySet":true,"proxy":"127.0.0.1:9050","anonSet":true,"anonymous":"tor"`},
	{"tor without a proxy", `"anonSet":true,"anonymous":"tor"`},
	{"anonymous mode through the own relay", `"anonSet":true,"anonymous":"relay"`},
	{"pinned own relay", `"pinnedGuards":["203.0.113.7:4001/abababababababababababababababababababababababababababababababab?sni=example.com&srv=1"]`},
	// a hand edit that does not parse is still a wish to go through something
	{"proxy that does not parse", `"proxySet":true,"proxy":"not a proxy"`},
	{"pinned relay that does not parse", `"pinnedGuards":["not a relay"]`},
}

const ownRouteText = "В протоколе 2 прокси и Tor пока не поддерживаются: сеть не запущена, чтобы не раскрыть адрес. Отключите прокси или выберите протокол 1"

func TestAProfileWithItsOwnRouteStaysOnProtocol1UnlessItChose2(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("ECHOFOG_PROTOCOL", "")
	save := func(profile, settings string) {
		dir := filepath.Join(home, ".echofog", "profiles", profile)
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, settingsFileName), []byte(settings), 0o600))
	}
	for i, c := range ownRouteSettings {
		t.Run(c.name, func(t *testing.T) {
			no, two := "no-choice-"+string(rune('a'+i)), "chose-2-"+string(rune('a'+i))
			save(no, "{"+c.settings+"}")
			save(two, `{"protocol":2,`+c.settings+"}")
			require.Equal(t, config.ProtocolV1, GetConfiguredConfig(no).Protocol, "no choice: protocol 1")
			require.Equal(t, config.ProtocolV2, GetConfiguredConfig(two).Protocol, "a saved choice of 2 is kept")
		})
	}
	// switched off again, the profile is an ordinary one
	save("off", `{"proxySet":true,"proxy":"","anonSet":true,"anonymous":""}`)
	require.Equal(t, config.ProtocolV2, GetConfiguredConfig("off").Protocol)
}

// peerWithSettings is a registered protocol 2 peer whose settings file holds the given settings,
// applied as the start of the app applies them.
func peerWithSettings(t *testing.T, settings string) *v2Peer {
	t.Helper()
	p := newV2Peer(t, "a")
	require.NoError(t, os.WriteFile(settingsPath(p.node.Cfg), []byte(`{"protocol":2,`+settings+"}"), 0o600))
	loadPersistedSettings(p.node.Cfg)
	return p
}

func TestV2WithAnOwnRouteStartsNoNetwork(t *testing.T) {
	for _, c := range ownRouteSettings {
		t.Run(c.name, func(t *testing.T) {
			p := peerWithSettings(t, c.settings)
			p.start() // the app opens: the settings must stay reachable
			require.True(t, p.api.V2Blocked(), "the window is told why there is no network")
			require.False(t, p.api.V2Running(), "no runtime")
			p.mu.Lock()
			q, rt := p.q, p.rt
			p.mu.Unlock()
			require.Nil(t, q, "nothing listened")
			require.Nil(t, rt, "no dialer was built")
			require.False(t, p.api.GetNetworkStats().Online)

			_, err := p.api.GetContactLink()
			require.EqualError(t, err, ownRouteText)
			require.EqualError(t, p.api.NewContact(dto.ContactDTO{PubKey: testContactLink}), ownRouteText)
			require.EqualError(t, p.api.AddBootstrapNode("noise3://203.0.113.7:443"), ownRouteText)
			_, err = p.api.JoinInvite(testContactLink)
			require.EqualError(t, err, ownRouteText)

			// the lists of the window are empty, not an error about an unbuilt protocol
			rows, err := p.api.ChatRows()
			require.NoError(t, err)
			require.Empty(t, rows)
			contacts, err := p.api.GetContacts()
			require.NoError(t, err)
			require.Empty(t, contacts)
			groups, err := p.api.ListGroups()
			require.NoError(t, err)
			require.Empty(t, groups)

			// the TON servers are reached over plain TCP, past any proxy: they stay closed too
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, err = p.api.GetTonBalance(ctx)
			require.ErrorIs(t, err, errOwnRouteWallet)

			// and the person can take the route off here
			_, err = p.api.GetProxySettings()
			require.NoError(t, err)
			_, err = p.api.GetAnonymity()
			require.NoError(t, err)
			require.NoError(t, p.api.SetAnonymity("", false))
			require.NoError(t, p.api.SetProxySettings("", ""))
			require.NoError(t, p.api.SetProtocol(config.ProtocolV1))
		})
	}
}

// With no way to send them through, the app's own lookups are not made at all.
func TestV2BlockedMakesNoDirectLookup(t *testing.T) {
	for _, c := range ownRouteSettings {
		if c.name != "pinned own relay" && c.name != "proxy that does not parse" {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			p := peerWithSettings(t, c.settings)
			p.start()
			require.True(t, p.api.V2Blocked())
			require.Nil(t, p.api.OwnHTTPClient())
		})
	}
}

// A route saved while protocol 2 runs: a rebuild of the runtime does not bring the network back in
// the open, and the next start of a profile without a choice is told as protocol 1.
func TestV2ARouteSavedWhileRunningClosesTheNextStart(t *testing.T) {
	t.Setenv("ECHOFOG_PROTOCOL", "")
	p := newV2Peer(t, "a")
	p.start()
	require.False(t, p.api.V2Blocked())
	require.True(t, p.api.V2Running())
	require.Equal(t, config.ProtocolV2, p.api.SavedProtocol())

	require.NoError(t, p.api.SetProxySettings("127.0.0.1:1080", ""))
	require.Equal(t, config.ProtocolV1, p.api.SavedProtocol(), "no choice and a proxy: the next start is protocol 1")
	require.NoError(t, p.api.restartV2())
	require.True(t, p.api.V2Blocked())
	require.False(t, p.api.V2Running())
	_, err := p.api.GetContactLink()
	require.EqualError(t, err, ownRouteText)
	require.EqualError(t, p.api.NewContact(dto.ContactDTO{PubKey: testContactLink}), ownRouteText, "the stopped app is not asked")

	require.NoError(t, p.api.SetProxySettings("", ""))
	require.Equal(t, config.ProtocolV2, p.api.SavedProtocol(), "taken off: protocol 2 again")
}

func TestV2WithoutAnOwnRouteRunsAsBefore(t *testing.T) {
	p := peerWithSettings(t, `"proxySet":true,"proxy":"","anonSet":true,"anonymous":"","callRoute":"relay"`)
	p.start()
	require.False(t, p.api.V2Blocked())
	require.True(t, p.api.V2Running())
}
