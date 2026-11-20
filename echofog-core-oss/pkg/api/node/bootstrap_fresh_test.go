package node

import (
	"path/filepath"
	"testing"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/pkg/node"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// BOOT-RM-1: a fresh profile of the app has no entry node to dial until the person adds one (a
// link, an invitation, a node address); what they add is dialed at start and kept for the next.
func TestFreshProfileDialsNoBuiltInNode(t *testing.T) {
	cfg := config.DefaultConfig("t")
	cfg.Storage.DatabasePath = filepath.Join(t.TempDir(), "db")
	api := NewNodeApi(&node.Node{Cfg: cfg})

	assert.Empty(t, cfg.Network.BootstrapNodes, "the list the node dials at start")
	st, err := api.GetBootstrapNodes()
	require.NoError(t, err)
	assert.Empty(t, st.BuiltIn, "no built-in rows on the settings screen")

	entry := "1.2.3.4:4001/" + peerA
	require.NoError(t, api.AddBootstrapNode(entry))
	assert.Equal(t, []string{entry}, cfg.Network.BootstrapNodes, "the person's own entry is dialed")

	cfg2 := config.DefaultConfig("t")
	cfg2.Storage.DatabasePath = cfg.Storage.DatabasePath
	NewNodeApi(&node.Node{Cfg: cfg2})
	assert.Equal(t, []string{entry}, cfg2.Network.BootstrapNodes, "and kept for the next start")
}
