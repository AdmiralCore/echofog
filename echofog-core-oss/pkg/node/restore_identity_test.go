package node

import (
	"context"
	"encoding/hex"
	"path/filepath"
	"testing"

	"github.com/echofog/echofog-core/internal/config"
	v2identity "github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/require"
)

// whoAmI is everything of a profile that others know it by, and its wallet key.
type whoAmI struct {
	identityKey []byte
	peerID      types.PeerID
	nodeID      [32]byte // protocol 2
	walletKey   []byte
}

func emptyNode(t *testing.T) *Node {
	t.Helper()
	cfg := config.DefaultConfig("")
	cfg.Storage.DatabasePath = filepath.Join(t.TempDir(), "db")
	n := NewNode(context.Background(), cfg, "restore-identity")
	t.Cleanup(func() {
		n.Cancel()
		if n.Storage != nil {
			n.Storage.Close()
		}
	})
	return n
}

func who(t *testing.T, n *Node) whoAmI {
	t.Helper()
	var w whoAmI
	var err error
	w.identityKey, err = n.identity.GetPublicKey()
	require.NoError(t, err)
	w.peerID, err = n.identity.GetPeerID()
	require.NoError(t, err)
	w.walletKey, err = n.identity.GetWalletPublicKey()
	require.NoError(t, err)
	key, chain, err := n.V2Master()
	require.NoError(t, err)
	account, err := v2identity.FromMaster(key, chain, v2identity.DefaultAccount)
	require.NoError(t, err)
	defer account.Destroy()
	w.nodeID = account.NodeID()
	return w
}

// A fixed phrase always gives the same person and the same wallet address. A change of any of
// these values moves everybody who restores to another account.
func TestRestorePhraseVector(t *testing.T) {
	const phrase = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"
	t.Setenv("ECHOFOG_TON_NETWORK", "mainnet")
	n := emptyNode(t)
	require.NoError(t, n.Recover(phrase, nil, []byte("a password")))
	got := who(t, n)
	require.Equal(t, "289e5e82407b93d2c9ff6eaff81da2c8db971b505036fa1d72f9438531662b84", hex.EncodeToString(got.identityKey))
	require.Equal(t, "6310ad3616f00b2cf9903c2bf46bcafb41293b30727256866c8521b98ae0e5c6", hex.EncodeToString(got.peerID[:]))
	require.Equal(t, "dc511d691815e1af2a0549ab64aecc244f932315e4d6da979f920c2861455b0e", hex.EncodeToString(got.nodeID[:]))
	n.initTonWallet() // what a start does; the address is derived offline
	require.NotNil(t, n.TonWallet)
	require.Equal(t, "UQCpM4RTiuSz06iH_4GeVyRuBcF-208SC4OSNbpk4sOmCIr4", n.TonWallet.Address())
}

// The phrase shown at registration, restored into an empty data directory, gives the same person:
// the same identity key, the same IDs and the same wallet key.
func TestRestoreByPhraseGivesTheRegisteredIdentity(t *testing.T) {
	for name, phrasePass := range map[string]string{"phrase only": "", "with a passphrase": "extra words"} {
		t.Run(name, func(t *testing.T) {
			created := emptyNode(t)
			phrase, err := created.Register([]byte("first password"), []byte(phrasePass))
			require.NoError(t, err)
			want := who(t, created)

			restored := emptyNode(t)
			require.NoError(t, restored.Recover(phrase, []byte(phrasePass), []byte("second password")))
			require.Equal(t, want, who(t, restored))
		})
	}
}
