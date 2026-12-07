package node

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/v2/app"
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

// A PC profile made by a link hands over the same root as the one it was made from; a profile that is not unlocked hands over
// nothing and says why.
func TestTheRootOfALinkedAndOfALockedProfile(t *testing.T) {
	main, linked, locked := newFacadeNode(t, config.ProtocolV2), newFacadeNode(t, config.ProtocolV2), newFacadeNode(t, config.ProtocolV2)
	t.Cleanup(func() { // Windows does not remove the temporary folder of an open database
		for _, a := range []*NodeApi{main, linked} {
			if a.node.Storage != nil {
				a.node.Storage.Close()
			}
		}
	})
	_, err := main.Register("первый пароль", "")
	require.NoError(t, err)
	want, err := main.v2LinkRoot()
	require.NoError(t, err)
	require.NoError(t, linked.node.RecoverFromRoot(append([]byte(nil), want...), []byte("другой пароль")))
	got, err := linked.v2LinkRoot()
	require.NoError(t, err)
	require.Equal(t, want, got)

	_, err = locked.v2LinkRoot()
	require.ErrorIs(t, err, app.ErrLinkLocked)
}

// The desktop asks the app password again at the "yes" of a link.
func TestTheDesktopAsksThePasswordToLink(t *testing.T) {
	a := newV2Peer(t, "link")
	a.start()
	require.NoError(t, a.api.v2LinkAuth("пароль-link"))
	require.ErrorIs(t, a.api.v2LinkAuth("пароль-другой"), app.ErrLinkPassword)
	require.ErrorIs(t, a.api.v2LinkAuth(""), app.ErrLinkPassword)
}
