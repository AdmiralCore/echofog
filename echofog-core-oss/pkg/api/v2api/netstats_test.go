package v2api

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/stretchr/testify/require"
)

// statsApp is an app layer that only knows the network status: two sessions, running.
type statsApp struct{ AppLayer }

func (statsApp) NetStatus() app.NetStatus { return app.NetStatus{Running: true, Sessions: 2} }

// TestNetworkStatsUsesLiveSessions: the legacy NetworkStats of the facade counts the live sessions
// of the keeper, not the raw table that keeps a closed session until the sweep.
func TestNetworkStatsUsesLiveSessions(t *testing.T) {
	b := &NetBackend{app: statsApp{}, link: func() LinkStatus {
		return LinkStatus{State: LinkConnected, Sessions: 1}
	}}
	got := b.GetNetworkStats()
	require.True(t, got.Online)
	require.Equal(t, 1, got.ConnectedPeers)
	require.Equal(t, 1, got.Sessions)

	b.link = func() LinkStatus { return LinkStatus{State: LinkOffline, Reason: ReasonNetwork} }
	got = b.GetNetworkStats()
	require.False(t, got.Online, "a dead session in the table is not a connection")
	require.Zero(t, got.ConnectedPeers)
	require.Zero(t, got.Sessions)
}

// TestNetworkStatsReportsThreeLinkStates: the facade tells the UI offline, connecting and
// connected (N), with a class and without an address.
func TestNetworkStatsReportsThreeLinkStates(t *testing.T) {
	cases := []struct {
		name string
		link LinkStatus
		want LinkStatus
	}{
		{"offline", LinkStatus{State: LinkOffline, Reason: ReasonNetwork}, LinkStatus{State: LinkOffline, Reason: ReasonNetwork}},
		{"connecting", LinkStatus{State: LinkConnecting, Reason: v2node.FailTimeout}, LinkStatus{State: LinkConnecting, Reason: "timeout"}},
		{"connected", LinkStatus{State: LinkConnected, Sessions: 2}, LinkStatus{State: LinkConnected, Sessions: 2}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := &NetBackend{app: statsApp{}}
			ls := tc.link
			b.link = func() LinkStatus { return ls }
			got := b.GetNetworkStats()
			require.Equal(t, string(tc.want.State), got.State)
			require.Equal(t, tc.want.Reason, got.Reason)
			require.Equal(t, tc.want.Sessions, got.Sessions)
		})
	}
}
