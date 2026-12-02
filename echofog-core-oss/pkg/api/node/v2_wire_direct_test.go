package node

import (
	"encoding/hex"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/v2/frame"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
)

// What direct paths need is in the configuration of the desktop's runtime.
func TestV2DesktopConfigWiresDirectPaths(t *testing.T) {
	p := newV2Peer(t, "wire")
	var got v2node.Config
	p.api.v2h.OnConfig = func(c *v2node.Config) { got = *c }
	p.start()

	require.True(t, slices.Contains(got.Features, uint32(frame.FeatureObservedAddr)), "features %v", got.Features)
	require.True(t, got.Profile.PathMigration, "path-migration comes from the profile")
	require.NotNil(t, got.PunchNet, "no punch network")
	require.False(t, got.Profile.PortMapping, "a listener of node.json is mapped without anybody asking")
	require.False(t, got.AllowBirthday, "birthday punching is the owner's switch")
	require.NotNil(t, got.Direct.Peer, "who may learn the address is left to the default: contacts only")
	require.False(t, got.Direct.Peer([32]byte{1}), "a stranger may learn the address")
}

// Two contacts may learn each other's address.
func TestV2DesktopTellsItsAddressToContacts(t *testing.T) {
	a, b := newV2Peer(t, "a"), newV2Peer(t, "b")
	a.other, b.other = b, a
	var cfg v2node.Config
	a.api.v2h.OnConfig = func(c *v2node.Config) { cfg = *c }
	a.start()
	b.start()
	befriend(t, a, b)
	require.NotNil(t, cfg.Direct.Peer)
	var id [32]byte
	raw, err := hex.DecodeString(b.wantNode())
	require.NoError(t, err)
	copy(id[:], raw)
	eventually(t, "b is a peer that may learn a's address", func() bool { return cfg.Direct.Peer(id) })
}

// A desktop without a listener punches from a socket of its own and asks the router to forward that
// socket's port only. Nothing of it is in a card.
func TestV2DesktopWithoutAListenerPunchesFromItsOwnSocket(t *testing.T) {
	p := newV2Peer(t, "socket")
	p.api.v2h.Listen = nil
	var got v2node.Config
	p.api.v2h.OnConfig = func(c *v2node.Config) { got = *c }
	p.start()

	ps, ok := got.PunchNet.(*v2node.PunchSocket)
	require.True(t, ok, "punch network %T", got.PunchNet)
	require.True(t, ps.MapPort, "the socket's port is not forwarded")
	require.False(t, got.Profile.PortMapping, "listener ports are forwarded by default")
	require.Empty(t, got.Listeners)
	require.Empty(t, got.ListenerSources, "the socket is a listener of the node")
}
