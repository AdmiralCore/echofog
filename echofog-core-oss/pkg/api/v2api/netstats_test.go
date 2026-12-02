package v2api

import (
	"testing"

	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/stretchr/testify/require"
)

// TestNetworkStatsUsesLiveSessions: the legacy NetworkStats of the facade counts the live sessions
// of the keeper, not the raw table that keeps a closed session until the sweep.
func TestNetworkStatsUsesLiveSessions(t *testing.T) {
	b := &v2NetBackend{app: &stubV2App{}, link: func() v2LinkStatus {
		return v2LinkStatus{State: v2LinkConnected, Sessions: 1}
	}}
	got := b.GetNetworkStats()
	require.True(t, got.Online)
	require.Equal(t, 1, got.ConnectedPeers)
	require.Equal(t, 1, got.Sessions)

	b.link = func() v2LinkStatus { return v2LinkStatus{State: v2LinkOffline, Reason: v2ReasonNetwork} }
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
		link v2LinkStatus
		want v2LinkStatus
	}{
		{"offline", v2LinkStatus{State: v2LinkOffline, Reason: v2ReasonNetwork}, v2LinkStatus{State: v2LinkOffline, Reason: v2ReasonNetwork}},
		{"connecting", v2LinkStatus{State: v2LinkConnecting, Reason: v2node.FailTimeout}, v2LinkStatus{State: v2LinkConnecting, Reason: "timeout"}},
		{"connected", v2LinkStatus{State: v2LinkConnected, Sessions: 2}, v2LinkStatus{State: v2LinkConnected, Sessions: 2}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := &v2NetBackend{app: &stubV2App{}}
			ls := tc.link
			b.link = func() v2LinkStatus { return ls }
			got := b.GetNetworkStats()
			require.Equal(t, string(tc.want.State), got.State)
			require.Equal(t, tc.want.Reason, got.Reason)
			require.Equal(t, tc.want.Sessions, got.Sessions)
		})
	}
}
