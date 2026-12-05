package node

import (
	"fmt"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
)

// A desktop with a real socket answers invitations on it: it issues one and keeps running, hidden
// too, and starts again with a live invitation.
func TestV2HiddenDesktopWithALiveInvitationRuns(t *testing.T) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	port := c.LocalAddr().(*net.UDPAddr).Port
	require.NoError(t, c.Close())

	p := newV2Peer(t, "hidden")
	p.other = p
	p.api.v2h.Listen, p.api.v2h.AccessListener = nil, nil
	writeV2NodeJSON(t, p.api, fmt.Sprintf(`{"listen":"127.0.0.1:%d","advertise":"127.0.0.1"}`, port))
	p.start()
	require.NoError(t, p.api.SetAccessMode("hidden"))
	require.True(t, p.api.V2Running())
	first, err := p.api.CreatePass(PassRequest{Label: "a", Days: 7, Devices: 1})
	require.NoError(t, err)
	require.NotEmpty(t, first.Link)
	st, err := p.api.GetAccessStatus()
	require.NoError(t, err)
	require.Equal(t, "hidden", st.Mode)
	_, err = p.api.CreatePass(PassRequest{Label: "b", Days: 7, Devices: 1})
	require.NoError(t, err)
	// each change of mode restarts the runtime, here with two live invitations
	require.NoError(t, p.api.SetAccessMode("public"))
	require.NoError(t, p.api.SetAccessMode("hidden"), "a restart with live invitations")
	require.True(t, p.api.V2Running())
}
