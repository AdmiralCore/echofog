package node

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/v2/identity"
)

// GUEST-BOOTSTRAP: the desktop is the main device of a link, so it must hand over the root of its own account.
func TestTheDesktopCanLinkADevice(t *testing.T) {
	a := newV2Peer(t, "link")
	a.start()

	// a node without a root answers every text with "linking is not available here"
	_, err := a.api.LinkDeviceScan("не приглашение")
	require.Error(t, err)
	require.Equal(t, "Это не приглашение для привязки устройства", err.Error())

	root, err := a.api.v2LinkRoot()
	require.NoError(t, err)
	require.Len(t, root, 64)
	key, chain, err := a.node.V2Master()
	require.NoError(t, err)
	want, err := identity.FromMaster(key, chain, identity.DefaultAccount)
	require.NoError(t, err)
	got, err := identity.FromMaster(root[:32], root[32:], identity.DefaultAccount)
	require.NoError(t, err)
	require.Equal(t, want.NodeID(), got.NodeID(), "the root is not of this account")
}
