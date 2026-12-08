package node_test

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/pkg/node"
	"github.com/stretchr/testify/require"
)

// Under protocol 2 the new password opens the profile and the old one is refused, and the keys v2
// derives its account from stay as they were: they come from the root, not from the password.
func TestChangePasswordUnderProtocol2(t *testing.T) {
	cfg := rememberProfile(t)
	cfg.Protocol = config.ProtocolV2
	open := func(password string) (*node.Node, error) {
		n := node.NewNode(context.Background(), cfg, "v2")
		if err := n.Login([]byte(password)); err != nil {
			return nil, err
		}
		require.NoError(t, n.Start())
		return n, nil
	}
	reg := node.NewNode(context.Background(), cfg, "reg")
	_, err := reg.Register([]byte("right-pass"), []byte(""))
	require.NoError(t, err)
	reg.Stop()

	n, err := open("right-pass")
	require.NoError(t, err)
	key, chain, err := n.V2Master()
	require.NoError(t, err)
	require.NoError(t, n.ChangePassword([]byte("right-pass"), []byte("new-pass-1")))
	n.Stop()

	_, err = open("right-pass")
	require.Error(t, err, "the old password")
	n, err = open("new-pass-1")
	require.NoError(t, err)
	defer n.Stop()
	gotKey, gotChain, err := n.V2Master()
	require.NoError(t, err)
	require.Equal(t, key, gotKey)
	require.Equal(t, chain, gotChain)
}
