package node

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/node"
	"github.com/stretchr/testify/require"
)

// SEC-REST-1: clips and booth pictures are not left in the shared temporary folder of the system; they live in the
// profile's folder and go when the node stops and when it starts again (after a crash).

func privTempAPI(t *testing.T) (*NodeApi, string) {
	root := t.TempDir()
	cfg := config.DefaultConfig("t")
	cfg.Storage.DatabasePath = filepath.Join(root, "db")
	return NewNodeApi(node.NewNode(t.Context(), cfg, "t")), root
}

func inside(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != "." && !strings.HasPrefix(rel, "..")
}

func TestBoothAndClipFoldersAreInsideTheProfile(t *testing.T) {
	api, root := privTempAPI(t)
	require.True(t, inside(root, api.boothState().dir), "booth folder %s is outside the profile %s", api.boothState().dir, root)
	require.True(t, inside(root, api.privateTemp("clips")), "clip folder outside the profile")
	require.NotEqual(t, filepath.Join(os.TempDir(), "echofog-booth"), api.boothState().dir)
}

func TestPrivateTempGoesAtStartAndStop(t *testing.T) {
	api, _ := privTempAPI(t)
	for _, kind := range []string{"clips", "booth"} {
		dir := api.privateTemp(kind)
		require.NoError(t, os.MkdirAll(dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "left.bin"), []byte("x"), 0o600))
	}
	api.clearPrivateTemp()
	_, err := os.Stat(filepath.Dir(api.privateTemp("clips")))
	require.True(t, os.IsNotExist(err), "the private temporary folder stayed: %v", err)
}

// What older builds left in the system's temporary folder is removed too.
func TestLegacyTempFoldersAreRemoved(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	for _, d := range []string{"echofog-clips", "echofog-booth"} {
		require.NoError(t, os.MkdirAll(filepath.Join(os.TempDir(), d), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(os.TempDir(), d, "old"), []byte("x"), 0o600))
	}
	purgeLegacyTemp()
	for _, d := range []string{"echofog-clips", "echofog-booth"} {
		_, err := os.Stat(filepath.Join(os.TempDir(), d))
		require.True(t, os.IsNotExist(err), "%s stayed", d)
	}
}

// StopNode itself clears the folder (not only the helper).
func TestStopNodeClearsPrivateTemp(t *testing.T) {
	api, _ := privTempAPI(t)
	dir := api.privateTemp("clips")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "clip-1.mp4"), []byte("x"), 0o600))
	api.StopNode()
	_, err := os.Stat(dir)
	require.True(t, os.IsNotExist(err), "a clip stayed after the node stopped: %v", err)
}

// SEC-REST-1b: a start clears what a crash left before anything else, even a start that then fails: the profile's
// temporary folder and the old folders in the system's temporary one.
func TestStartNodeClearsTheTemporaryFoldersFirst(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	api, _ := privTempAPI(t)
	own := api.privateTemp("booth")
	require.NoError(t, os.MkdirAll(own, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(own, "shot.png"), []byte("x"), 0o600))
	for _, d := range []string{"echofog-clips", "echofog-booth"} {
		require.NoError(t, os.MkdirAll(filepath.Join(os.TempDir(), d), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(os.TempDir(), d, "old"), []byte("x"), 0o600))
	}
	require.Error(t, api.StartNode(), "a node without a login started")
	_, err := os.Stat(own)
	require.True(t, os.IsNotExist(err), "the profile's temporary folder stayed: %v", err)
	for _, d := range []string{"echofog-clips", "echofog-booth"} {
		_, err := os.Stat(filepath.Join(os.TempDir(), d))
		require.True(t, os.IsNotExist(err), "%s stayed after a start", d)
	}
}

// clipCalls is the v2 call layer as far as the clip gate needs it.
type clipCalls struct {
	v2Calls
	cm *call.CallManager
}

func (c clipCalls) Manager() *call.CallManager { return c.cm }

// SEC-REST-1b: when the v2 call layer is attached, clips go into the profile's folder, not the shared temporary one.
func TestClipGatePutsClipsInTheProfile(t *testing.T) {
	root := t.TempDir()
	cfg := config.DefaultConfig("t")
	cfg.Protocol = config.ProtocolV2
	cfg.Storage.DatabasePath = filepath.Join(root, "db")
	api := NewNodeApi(node.NewNode(t.Context(), cfg, "t"))
	cm := call.NewCallManager(nil, nil, types.PeerID{})
	require.False(t, inside(root, cm.ClipDir()), "the default clip folder is already in the profile")
	api.AttachV2Calls(clipCalls{cm: cm})
	api.AttachClipGate()
	require.True(t, inside(root, cm.ClipDir()), "clips go to %s, outside the profile %s", cm.ClipDir(), root)
}
